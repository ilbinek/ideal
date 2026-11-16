package agent

import (
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/server"
)

// What Ideal asks of a running server, beyond reporting: messages to the
// players and the game's own server commands (#kick, #lock, #shutdown, …).
//
// A server command needs the serverCommandPassword of the server's config,
// which Ideal fills in at launch. It travels to the add-on with each command,
// over the loopback connection the add-on opened with its token.

const (
	// commandTimeout is how long an ordinary command may take to be answered.
	// The add-on fetches commands once a second.
	commandTimeout = 5 * time.Second
	// shutdownTimeout is shorter: whoever stops a server waits behind it, and
	// a server that does not answer is stopped another way.
	shutdownTimeout = 3 * time.Second
	// maxMessage bounds a message to the players, in characters.
	maxMessage = 300
	// sqfTimeout is how long code from the console may take to answer. It
	// runs inside one frame of the game; what takes longer than this has
	// stalled the server.
	sqfTimeout = 10 * time.Second
	// MaxSQFCode bounds code from the console, in bytes.
	MaxSQFCode = 16 << 10
)

// Errors of the commands.
var (
	// ErrRefused means the game did not take the command. With a command
	// Ideal wrote itself, the password is what was wrong.
	ErrRefused = errors.New("the server did not accept the command. Its serverCommandPassword was probably changed in server.cfg after the server started; restart the server, or put the old password back")
	// ErrNoCommandPassword means the config has no serverCommandPassword.
	ErrNoCommandPassword = errors.New("this server's server.cfg has no serverCommandPassword, which admin commands need. Ideal fills one in when it starts the server; restart the server")
	// ErrNotOnServer means the player a command is about is not connected.
	ErrNotOnServer = errors.New("that player is not connected to the server")
)

// InputError is a command that was not sent because what it was given cannot
// be right: an empty message, an id that is no Steam id.
type InputError struct{ msg string }

func (e *InputError) Error() string { return e.msg }

func inputError(format string, args ...any) error {
	return &InputError{msg: fmt.Sprintf(format, args...)}
}

// Unreachable reports whether an error means the add-on is in no position to
// take a command at all: not connected, or no mission from which it fetches
// them. Something else may then do the job.
func Unreachable(err error) bool {
	return errors.Is(err, ErrNotConnected) || errors.Is(err, ErrNoMission)
}

// CleanMessage makes a message one line of printable text of bounded length,
// which is how it is sent.
func CleanMessage(message string) string {
	message = strings.Join(strings.FieldsFunc(message, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}), " ")
	if runes := []rune(message); len(runes) > maxMessage {
		message = string(runes[:maxMessage])
	}
	return message
}

// Say shows a message in the chat of everyone playing on a server.
func (h *Hub) Say(serverID int, message string) error {
	message = CleanMessage(message)
	if message == "" {
		return inputError("the message is empty")
	}
	res, err := h.Send(serverID, "say", []any{message}, commandTimeout)
	if err != nil {
		return err
	}
	return resultError(res)
}

// resultError turns the add-on's "no" into an error.
func resultError(res CommandResult) error {
	if res.OK {
		return nil
	}
	if reason, _ := res.Value.(string); reason != "" && reason != "refused" {
		return errors.New(reason)
	}
	return ErrRefused
}

// password returns the serverCommandPassword a running server was started
// with: the one of its launch, or after a restart of Ideal the one in its
// config.
func (h *Hub) password(serverID int) (string, error) {
	h.mu.Lock()
	password := ""
	if st := h.servers[serverID]; st != nil {
		password = st.cmdPassword
	}
	h.mu.Unlock()
	if password == "" {
		password = h.cmdPassword(serverID)
	}
	if password == "" {
		return "", ErrNoCommandPassword
	}
	return password, nil
}

// ServerCommand has the game carry out one of its server commands, such as
// "#lock". The caller writes the command; nothing a user typed belongs in it
// unchecked.
func (h *Hub) ServerCommand(serverID int, command string) error {
	return h.serverCommand(serverID, command, commandTimeout)
}

func (h *Hub) serverCommand(serverID int, command string, timeout time.Duration) error {
	if !strings.HasPrefix(command, "#") || strings.ContainsFunc(command, unicode.IsControl) {
		return inputError("%q is not a server command", command)
	}
	// Looked at before the password is: without a mission nothing would
	// fetch the command, whatever the password.
	if err := h.CanCommand(serverID); err != nil {
		return err
	}
	password, err := h.password(serverID)
	if err != nil {
		return err
	}
	res, err := h.Send(serverID, "servercmd", []any{password, command}, timeout)
	if err != nil {
		return err
	}
	return resultError(res)
}

// CanCommand reports whether a server's add-on is in a position to take a
// command right now: connected, and in a mission whose game loop is turning.
// The error says which of these is missing.
func (h *Hub) CanCommand(serverID int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.servers[serverID]
	switch {
	case st == nil || st.session == "":
		return ErrNotConnected
	case !st.playing || st.frozen:
		return ErrNoMission
	}
	return nil
}

// SQFResult is what code run from the console came to.
type SQFResult struct {
	// Text is the value the code returned, as the game writes it (str).
	Text string `json:"text"`
	// Cut says Text is only the beginning of it.
	Cut bool `json:"cut"`
	// Nothing says the code returned no value at all. A script error ends
	// the same way; the game writes those to the server's RPT.
	Nothing bool `json:"nothing"`
}

// CleanSQF checks code from the console and returns it as it is sent: with
// the line ends of one system.
func CleanSQF(code string) (string, error) {
	code = strings.ReplaceAll(code, "\r\n", "\n")
	switch {
	case strings.TrimSpace(code) == "":
		return "", inputError("there is no code to run")
	case len(code) > MaxSQFCode:
		return "", inputError("the code is %d bytes long; the console takes up to %d", len(code), MaxSQFCode)
	case !utf8.ValidString(code) || strings.IndexByte(code, 0) >= 0:
		return "", inputError("the code is not text")
	}
	return code, nil
}

// RunSQF runs code on a server, in the mission that is running, and returns
// what it came to. This is the one command that carries what a person typed:
// whoever may call it can do on the server whatever a script can.
func (h *Hub) RunSQF(serverID int, code string) (SQFResult, error) {
	code, err := CleanSQF(code)
	if err != nil {
		return SQFResult{}, err
	}
	res, err := h.Send(serverID, "sqf", []any{code}, sqfTimeout)
	if err != nil {
		return SQFResult{}, err
	}
	if err := resultError(res); err != nil {
		return SQFResult{}, err
	}
	parts, _ := res.Value.([]any)
	return SQFResult{Text: text(parts, 0), Cut: flag(parts, 1), Nothing: flag(parts, 2)}, nil
}

// Shutdown asks the game to shut down, and reports whether it said it would.
// It implements server.Addon.
func (h *Hub) Shutdown(serverID int) bool {
	err := h.serverCommand(serverID, "#shutdown", shutdownTimeout)
	if err != nil && !Unreachable(err) {
		log.Printf("[AGENT] server %d: shutting down through the add-on did not work: %v", serverID, err)
	}
	return err == nil
}

// Tell implements server.Addon: Say, with word on whether the add-on was in a
// position to try at all.
func (h *Hub) Tell(serverID int, message string) (tried bool, err error) {
	err = h.Say(serverID, message)
	return !Unreachable(err), err
}

// steamID is what a player's id looks like. The headless clients' ids (HC…)
// and the server's own are not Steam ids, and are left alone on purpose.
var steamID = regexp.MustCompile(`^[0-9]{5,20}$`)

// connected returns the player with that id, if they are on the server.
func (h *Hub) connected(serverID int, uid string) (Player, error) {
	if !steamID.MatchString(uid) {
		return Player{}, inputError("%q is not a Steam id", uid)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if st := h.servers[serverID]; st != nil {
		if p, ok := st.roster[uid]; ok && !p.Headless {
			return p, nil
		}
	}
	return Player{}, ErrNotOnServer
}

// Kick removes a connected player from the server. They can join again.
func (h *Hub) Kick(serverID int, uid string) (Player, error) {
	p, err := h.connected(serverID, uid)
	if err != nil {
		return p, err
	}
	h.markLeaving(serverID, uid, database.LeftKicked)
	if err := h.ServerCommand(serverID, "#kick "+uid); err != nil {
		h.unmarkLeaving(serverID, uid)
		return p, err
	}
	return p, nil
}

// Ban puts a connected player on the game's own ban list (ban.txt in the
// server's folder) and removes them from the server.
func (h *Hub) Ban(serverID int, uid string) (Player, error) {
	p, err := h.connected(serverID, uid)
	if err != nil {
		return p, err
	}
	h.markLeaving(serverID, uid, database.LeftBanned)
	if err := h.ServerCommand(serverID, `#exec ban "`+uid+`"`); err != nil {
		h.unmarkLeaving(serverID, uid)
		return p, err
	}
	// The ban keeps them from coming back; this makes them leave now, in
	// case the ban alone does not. It fails harmlessly if they are gone.
	if err := h.ServerCommand(serverID, "#kick "+uid); err != nil {
		log.Printf("[AGENT] server %d: kick after ban: %v", serverID, err)
	}
	return p, nil
}

// Lock keeps new players from joining.
func (h *Hub) Lock(serverID int) error { return h.ServerCommand(serverID, "#lock") }

// Unlock lets new players in again.
func (h *Hub) Unlock(serverID int) error { return h.ServerCommand(serverID, "#unlock") }

// What can be done about the running mission.
const (
	MissionRestart  = "restart"  // start the running mission again
	MissionReassign = "reassign" // back to the role selection, same mission
	MissionSelect   = "select"   // back to the mission selection
	MissionChange   = "change"   // load another mission
)

// missionName is what #mission can be given without the name being taken
// apart: the command's next word would be read as a difficulty.
var missionName = regexp.MustCompile(`^[^\s"#;]+$`)

// Mission acts on the running mission. name is the mission to change to, as
// its file is called without ".pbo", and is used by MissionChange only.
func (h *Hub) Mission(serverID int, action, name string) error {
	switch action {
	case MissionRestart:
		return h.ServerCommand(serverID, "#restart")
	case MissionReassign:
		return h.ServerCommand(serverID, "#reassign")
	case MissionSelect:
		return h.ServerCommand(serverID, "#missions")
	case MissionChange:
		if !missionName.MatchString(name) {
			return inputError("the mission name %q cannot be given to the server: it has a space or a quote in it", name)
		}
		return h.ServerCommand(serverID, "#mission "+name)
	}
	return inputError("unknown mission action %q", action)
}

// commandPasswordFromConfig is the default for Hub.cmdPassword.
func commandPasswordFromConfig(serverID int) string {
	srv, err := database.GetServer(serverID)
	if err != nil {
		return ""
	}
	return server.ServerCommandPassword(srv.Slug)
}
