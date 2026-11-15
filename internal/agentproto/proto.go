// Package agentproto is the wire format between Ideal and the server add-on:
// the extension library that runs inside the game server process on one side,
// Ideal's agent listener on the other. Both are built from this package, so
// they cannot disagree about it within one build; Version tells builds apart.
//
// The add-on talks to Ideal, never the other way round: it is an HTTP client
// of a listener on the loopback interface. Everything it sends carries the
// bearer token Ideal handed the server process at launch.
//
//	POST PathHello   Hello      -> HelloReply   once per start, and after "unknown session"
//	POST PathUp      UpBatch    -> 204          what the game reports
//	POST PathDown    DownPoll   -> DownReply    held open until a command waits or the poll time is up
//
// What the game reports and what Ideal asks for are arrays, because arrays are
// what the game's script language passes in and out of an extension. The
// extension does not look inside them: which array means what is agreed
// between the add-on's scripts and Ideal alone (see the message kinds below).
package agentproto

// Version is the protocol version. A listener refuses a Hello of another one.
const Version = 1

// Environment variables through which Ideal tells the server process, and so
// the extension loaded into it, where to report and how to prove who it is.
const (
	// EnvURL is the listener's base address, such as http://127.0.0.1:47711.
	EnvURL = "IDEAL_AGENT_URL"
	// EnvToken is the bearer token of this launch.
	EnvToken = "IDEAL_AGENT_TOKEN"
	// EnvServer is the id of the server in Ideal.
	EnvServer = "IDEAL_AGENT_SERVER"
)

// Request paths on the listener.
const (
	PathHello = "/agent/v1/hello"
	PathUp    = "/agent/v1/up"
	PathDown  = "/agent/v1/down"
)

// MaxBody bounds every request and reply body.
const MaxBody = 1 << 20

// Hello opens a session.
type Hello struct {
	Proto int `json:"proto"`
	// Ext is the extension's own version, for the log.
	Ext string `json:"ext"`
	// Server is the server id from the environment.
	Server int `json:"server"`
	// PID is the process the extension runs in.
	PID int `json:"pid"`
}

// HelloReply accepts a session.
type HelloReply struct {
	Proto int `json:"proto"`
	// Session names this session in every later request.
	Session string `json:"session"`
	// PollSeconds is how long the listener holds a PathDown request open.
	PollSeconds int `json:"pollSeconds"`
}

// Message is one thing the game reported.
type Message struct {
	// Kind says what it is; see the Msg constants.
	Kind string `json:"t"`
	// At is when the extension received it, in unix milliseconds.
	At int64 `json:"at"`
	// Data is the array the script passed, as it was.
	Data []any `json:"d"`
}

// UpBatch carries messages, oldest first.
type UpBatch struct {
	Session string `json:"session"`
	// Seq counts batches within a session, from 1. A batch sent again after
	// a failure keeps its number, so the listener can tell a repeat.
	Seq      uint64    `json:"seq"`
	Messages []Message `json:"messages"`
	// Dropped counts messages the extension had to throw away, since the last
	// batch, because its queue was full.
	Dropped uint64 `json:"dropped,omitempty"`
}

// DownPoll asks for commands.
type DownPoll struct {
	Session string `json:"session"`
	// Ack is the highest command id the extension has received. The listener
	// sends a command again until it is acknowledged.
	Ack uint64 `json:"ack"`
}

// Command is one thing Ideal asks the game to do.
type Command struct {
	// ID identifies the command in its result; ids rise within a session.
	ID   uint64 `json:"id"`
	Name string `json:"cmd"`
	Args []any  `json:"args"`
}

// DownReply carries the commands that wait, if any.
type DownReply struct {
	Commands []Command `json:"commands"`
}

// ErrorReply is the body of a refused request.
type ErrorReply struct {
	Error string `json:"error"`
	// Code is one of the Err constants where the client is meant to react.
	Code string `json:"code,omitempty"`
}

// ErrUnknownSession tells the extension to say Hello again: Ideal was
// restarted, or took the session for dead.
const ErrUnknownSession = "unknown_session"
