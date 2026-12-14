// Package notify sends notices to the admin's Discord webhook from one background
// worker, so a slow or hanging webhook never holds up whatever raised the notice.
package notify

import (
	"context"
	"log"
	"sync"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/discordhook"
)

// queueSize bounds how many notices can wait. Beyond it they are dropped and logged.
const queueSize = 32

// sendTimeout is how long one webhook call may take.
const sendTimeout = 10 * time.Second

// Message is one notice.
type Message struct {
	Title string
	// SubjectLabel names what the notice is about ("Server", "Mod", "Branch").
	SubjectLabel string
	Subject      string
	Detail       string
	// Excerpt is a few lines of log, shown in a block of their own.
	Excerpt string
	// Warning marks a notice that needs attention but isn't a failure.
	Warning bool

	// webhookURL is where Send found the notice should go.
	webhookURL string
}

// Notifier queues notices and sends them one at a time.
type Notifier struct {
	queue chan Message
	once  sync.Once
	send  func(Message) error
}

// New returns a notifier that hands each notice to send.
func New(send func(Message) error) *Notifier {
	return &Notifier{queue: make(chan Message, queueSize), send: send}
}

// Default sends to the Discord webhook from Settings.
var Default = New(sendDiscord)

// Send queues a notice for the Discord webhook from Settings. It never waits
// for the webhook. The webhook's address is read here, in the caller's
// goroutine: without one there is nothing to queue, and the worker never
// touches the database, which may be closed and opened again by then (tests
// do).
func Send(m Message) {
	cfg, err := database.GetConfig()
	if err != nil || cfg == nil || cfg.DiscordWebhookURL == "" {
		return // no settings saved yet, or no webhook
	}
	m.webhookURL = cfg.DiscordWebhookURL
	Default.Enqueue(m)
}

// Enqueue queues a notice. It never blocks: when the queue is full the notice is
// dropped and logged.
func (n *Notifier) Enqueue(m Message) {
	n.once.Do(func() { go n.run() })
	select {
	case n.queue <- m:
	default:
		log.Printf("[NOTIFY] queue full, dropping: %s (%s)", m.Title, m.Subject)
	}
}

func (n *Notifier) run() {
	for m := range n.queue {
		if err := n.send(m); err != nil {
			log.Printf("[NOTIFY] notification failed: %v", err)
		}
	}
}

func sendDiscord(m Message) error {
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	p := discordhook.Problem{
		Title:        m.Title,
		SubjectLabel: m.SubjectLabel,
		Subject:      m.Subject,
		Detail:       m.Detail,
		Excerpt:      m.Excerpt,
	}
	if m.Warning {
		p.Color = discordhook.ColorWarning
	}
	return discordhook.NotifyProblem(ctx, m.webhookURL, p)
}
