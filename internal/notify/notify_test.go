package notify

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestEnqueueNeverBlocksWhenTheWebhookHangs(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	var sends atomic.Int32
	n := New(func(Message) error {
		sends.Add(1)
		<-release
		return nil
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		// More than the queue holds, while the only worker is stuck.
		for range queueSize * 3 {
			n.Enqueue(Message{Title: "x"})
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a hanging webhook blocked Enqueue")
	}
	if got := sends.Load(); got > 1 {
		t.Fatalf("one worker sends one notice at a time, got %d in flight", got)
	}
}

func TestNoticesAreSentInOrder(t *testing.T) {
	got := make(chan string, 3)
	n := New(func(m Message) error {
		got <- m.Title
		return nil
	})
	for _, title := range []string{"a", "b", "c"} {
		n.Enqueue(Message{Title: title})
	}
	for _, want := range []string{"a", "b", "c"} {
		select {
		case title := <-got:
			if title != want {
				t.Fatalf("got %q, want %q", title, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("notice %q was never sent", want)
		}
	}
}
