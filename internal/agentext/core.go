package agentext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"arma3modmanager/internal/agentproto"
)

// Version is the extension's own version, reported in Hello and to the game.
const Version = "1.0.0"

// Limits. The game calls into the extension from its own main loop, so
// nothing here may grow without bound or wait on the network.
const (
	defaultQueueLimit = 2000 // messages waiting to go up
	batchSize         = 200  // messages per request
	commandLimit      = 256  // commands waiting for the game to fetch them
	// maxChunk is the most text one "poll" hands the game. The game's buffer
	// for an extension's answer was 10 kB for most of its life.
	maxChunk = 8000
)

// Config is what the extension needs to know. It comes from the environment
// of the server process.
type Config struct {
	// URL is the listener's base address. Empty means the server was not
	// started by Ideal: the extension then does nothing at all.
	URL    string
	Token  string
	Server int

	// The rest have defaults.
	HTTP       *http.Client
	QueueLimit int
	FlushEvery time.Duration
	// RetryMin and RetryMax bound the pause after a failed request.
	RetryMin, RetryMax time.Duration
}

// ConfigFromEnv reads the configuration Ideal put into the environment.
func ConfigFromEnv() Config {
	server, _ := strconv.Atoi(os.Getenv(agentproto.EnvServer))
	return Config{
		URL:    strings.TrimRight(os.Getenv(agentproto.EnvURL), "/"),
		Token:  os.Getenv(agentproto.EnvToken),
		Server: server,
	}
}

// Core is the extension: a queue of what the game reports on its way to
// Ideal, and a queue of what Ideal asks on its way to the game.
type Core struct {
	cfg Config

	mu      sync.Mutex
	up      []agentproto.Message
	dropped uint64
	// commands are waiting for the game, each written as a script array.
	commands []string
	// partial is the rest of a command too long for one answer.
	partial string
	// helloMu is held while a session is being opened.
	helloMu   sync.Mutex
	session   string
	pollSecs  int
	connected bool
	lastErr   string
	ack       uint64

	startOnce sync.Once
	wake      chan struct{}
	ctx       context.Context
	stop      context.CancelFunc
}

// New makes an extension core. Nothing runs until the game first calls it.
func New(cfg Config) *Core {
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{}
	}
	if cfg.QueueLimit <= 0 {
		cfg.QueueLimit = defaultQueueLimit
	}
	if cfg.FlushEvery <= 0 {
		cfg.FlushEvery = 250 * time.Millisecond
	}
	if cfg.RetryMin <= 0 {
		cfg.RetryMin = time.Second
	}
	if cfg.RetryMax <= 0 {
		cfg.RetryMax = 30 * time.Second
	}
	ctx, stop := context.WithCancel(context.Background())
	return &Core{cfg: cfg, wake: make(chan struct{}, 1), ctx: ctx, stop: stop}
}

// Close stops the background work. The game never calls it: the library lives
// as long as the server process. Tests do.
func (c *Core) Close() { c.stop() }

func (c *Core) enabled() bool { return c.cfg.URL != "" }

// Handle is one call from the game: a function name and its arguments, each
// written as a script value. maxOut is the size of the game's buffer for the
// answer; what is returned always fits. An answer that begins with "E:" is an
// error message.
//
//	version                      -> "<extension version>/<protocol version>"
//	up      "kind", [data…]      -> ""        report something to Ideal
//	poll                         -> ""        nothing waits
//	                                "0<text>" a whole command, or the last part of one
//	                                "1<text>" a part of a command; more follows
//	status                       -> [connected, queued, dropped, "last error"]
//
// It never blocks on the network and never panics into the game.
func (c *Core) Handle(function string, args []string, maxOut int) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fit(fmt.Sprintf("E:internal error: %v", r), maxOut)
		}
	}()
	switch function {
	case "version":
		return fit(fmt.Sprintf("%s/%d", Version, agentproto.Version), maxOut)
	case "up":
		return fit(c.handleUp(args), maxOut)
	case "poll":
		return c.handlePoll(maxOut)
	case "status":
		return fit(c.handleStatus(), maxOut)
	default:
		return fit("E:unknown function "+clip(function), maxOut)
	}
}

// fit cuts an answer to the game's buffer, which also holds a closing NUL.
func fit(s string, maxOut int) string {
	limit := maxOut - 1
	if limit < 0 {
		limit = 0
	}
	if len(s) <= limit {
		return s
	}
	return cutAtRune(s, limit)
}

// cutAtRune returns at most n bytes of s without splitting a character.
func cutAtRune(s string, n int) string {
	if n >= len(s) {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (c *Core) handleUp(args []string) string {
	if !c.enabled() {
		return ""
	}
	if len(args) != 2 {
		return "E:up takes a kind and an array"
	}
	kind, err := ParseValue(args[0])
	name, ok := kind.(string)
	if err != nil || !ok || name == "" || len(name) > 32 {
		return "E:the kind must be a short string"
	}
	data, err := ParseArray(args[1])
	if err != nil {
		return "E:" + err.Error()
	}
	c.mu.Lock()
	if len(c.up) >= c.cfg.QueueLimit {
		// Ideal is not listening. Old news is worth less than new.
		drop := len(c.up) - c.cfg.QueueLimit + 1
		c.up = append(c.up[:0], c.up[drop:]...)
		c.dropped += uint64(drop)
	}
	c.up = append(c.up, agentproto.Message{Kind: name, At: time.Now().UnixMilli(), Data: data})
	c.mu.Unlock()
	c.start()
	c.kick()
	return ""
}

func (c *Core) handlePoll(maxOut int) string {
	if !c.enabled() {
		return ""
	}
	c.start()
	room := min(maxOut-2, maxChunk) // one byte for the flag, one for the NUL
	if room < 16 {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.partial == "" {
		if len(c.commands) == 0 {
			return ""
		}
		c.partial = c.commands[0]
		c.commands = c.commands[1:]
	}
	if len(c.partial) <= room {
		out := "0" + c.partial
		c.partial = ""
		return out
	}
	part := cutAtRune(c.partial, room)
	c.partial = c.partial[len(part):]
	return "1" + part
}

func (c *Core) handleStatus() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	lastErr := c.lastErr
	if !c.enabled() {
		lastErr = "this server was not started by Ideal"
	}
	out, _ := FormatValue([]any{c.connected, len(c.up), c.dropped, lastErr})
	return out
}

func (c *Core) kick() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// start begins the background work on the first call that needs it.
func (c *Core) start() {
	c.startOnce.Do(func() {
		go c.guard(c.uplink)
		go c.guard(c.downlink)
	})
}

// guard keeps a loop running through a panic. A crash here would take the
// game server down with it.
func (c *Core) guard(loop func()) {
	for c.ctx.Err() == nil {
		func() {
			defer func() {
				if r := recover(); r != nil {
					c.setErr(fmt.Sprintf("internal error: %v", r))
				}
			}()
			loop()
		}()
		c.sleep(c.cfg.RetryMin)
	}
}

func (c *Core) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-c.ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (c *Core) setErr(msg string) {
	c.mu.Lock()
	c.lastErr = msg
	c.mu.Unlock()
}

// --- talking to Ideal -----------------------------------------------------

type httpError struct {
	status int
	code   string
	msg    string
}

func (e *httpError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.status, e.msg) }

func (c *Core) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	resp, err := c.cfg.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, agentproto.MaxBody))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var refused agentproto.ErrorReply
		_ = json.Unmarshal(data, &refused)
		if refused.Error == "" {
			refused.Error = strings.TrimSpace(clip(string(data)))
		}
		return &httpError{status: resp.StatusCode, code: refused.Code, msg: refused.Error}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// sessionID returns the open session, saying Hello first when there is none.
func (c *Core) sessionID() (string, error) {
	c.mu.Lock()
	id := c.session
	c.mu.Unlock()
	if id != "" {
		return id, nil
	}
	// One Hello at a time: both loops find themselves without a session at
	// the same moment, and two Hellos would open two sessions, of which the
	// listener keeps only the later.
	c.helloMu.Lock()
	defer c.helloMu.Unlock()
	c.mu.Lock()
	id = c.session
	c.mu.Unlock()
	if id != "" {
		return id, nil
	}
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	var reply agentproto.HelloReply
	err := c.post(ctx, agentproto.PathHello, agentproto.Hello{
		Proto:  agentproto.Version,
		Ext:    Version,
		Server: c.cfg.Server,
		PID:    os.Getpid(),
	}, &reply)
	if err != nil {
		return "", err
	}
	if reply.Session == "" {
		return "", errors.New("the listener opened no session")
	}
	c.mu.Lock()
	c.session = reply.Session
	c.pollSecs = reply.PollSeconds
	c.connected = true
	c.lastErr = ""
	c.ack = 0
	c.mu.Unlock()
	return reply.Session, nil
}

// failed notes a failed request. An "unknown session" answer means Ideal was
// restarted: the next request says Hello again.
func (c *Core) failed(session string, err error) {
	var refused *httpError
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connected = false
	c.lastErr = clip(err.Error())
	if errors.As(err, &refused) && refused.code == agentproto.ErrUnknownSession && c.session == session {
		c.session = ""
	}
}

// uplink sends what the game reported, in batches, oldest first. A batch that
// could not be sent is sent again, with the same number, before anything newer.
func (c *Core) uplink() {
	var (
		batch   []agentproto.Message
		dropped uint64
		seq     uint64 = 1
		pause          = c.cfg.RetryMin
		forSess string
	)
	for c.ctx.Err() == nil {
		if len(batch) == 0 {
			c.mu.Lock()
			n := min(len(c.up), batchSize)
			if n > 0 {
				batch = append(batch, c.up[:n]...)
				c.up = append(c.up[:0], c.up[n:]...)
				dropped, c.dropped = c.dropped, 0
			}
			c.mu.Unlock()
		}
		if len(batch) == 0 {
			timer := time.NewTimer(c.cfg.FlushEvery)
			select {
			case <-c.ctx.Done():
				timer.Stop()
				return
			case <-c.wake:
				timer.Stop()
				// A moment for more to arrive, so one tick's reports share a request.
				if !c.sleep(20 * time.Millisecond) {
					return
				}
			case <-timer.C:
			}
			continue
		}

		session, err := c.sessionID()
		if err == nil {
			if session != forSess {
				forSess, seq = session, 1
			}
			ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
			err = c.post(ctx, agentproto.PathUp, agentproto.UpBatch{Session: session, Seq: seq, Messages: batch, Dropped: dropped}, nil)
			cancel()
		}
		if err != nil {
			c.failed(session, err)
			if !c.sleep(pause) {
				return
			}
			pause = min(pause*2, c.cfg.RetryMax)
			continue
		}
		c.mu.Lock()
		c.connected = true
		c.mu.Unlock()
		batch, dropped, pause = batch[:0], 0, c.cfg.RetryMin
		seq++
	}
}

// downlink asks Ideal for commands, with a request Ideal holds open until
// there is one, and queues them for the game.
func (c *Core) downlink() {
	pause := c.cfg.RetryMin
	for c.ctx.Err() == nil {
		c.mu.Lock()
		full := len(c.commands) >= commandLimit
		c.mu.Unlock()
		if full {
			// The game is not fetching (no mission runs). Leave the rest with
			// Ideal, which knows they were not delivered.
			if !c.sleep(time.Second) {
				return
			}
			continue
		}

		session, err := c.sessionID()
		var reply agentproto.DownReply
		if err == nil {
			c.mu.Lock()
			ack, hold := c.ack, c.pollSecs
			c.mu.Unlock()
			if hold <= 0 {
				hold = 25
			}
			ctx, cancel := context.WithTimeout(c.ctx, time.Duration(hold+10)*time.Second)
			err = c.post(ctx, agentproto.PathDown, agentproto.DownPoll{Session: session, Ack: ack}, &reply)
			cancel()
		}
		if err != nil {
			c.failed(session, err)
			if !c.sleep(pause) {
				return
			}
			pause = min(pause*2, c.cfg.RetryMax)
			continue
		}
		pause = c.cfg.RetryMin

		c.mu.Lock()
		c.connected = true
		for _, cmd := range reply.Commands {
			if cmd.ID <= c.ack || c.session != session {
				continue
			}
			c.ack = cmd.ID
			text, err := FormatValue([]any{cmd.ID, cmd.Name, argsOrEmpty(cmd.Args)})
			if err != nil {
				// It cannot be put to the game; say so instead of losing it.
				c.up = append(c.up, agentproto.Message{
					Kind: "result", At: time.Now().UnixMilli(),
					Data: []any{float64(cmd.ID), false, "the extension could not pass this on: " + err.Error()},
				})
				continue
			}
			c.commands = append(c.commands, text)
		}
		c.mu.Unlock()
		c.kick()
	}
}

func argsOrEmpty(args []any) []any {
	if args == nil {
		return []any{}
	}
	return args
}
