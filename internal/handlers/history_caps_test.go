package handlers

import (
	"testing"

	"arma3modmanager/internal/database"
)

func TestHistoryKeepsCrashesWhenMessagesPileUp(t *testing.T) {
	id := newAutomationServer(t)
	if err := database.AddServerEvent(id, database.EventExited, "system", "the one that matters"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1100; i++ {
		if err := database.AddServerEvent(id, database.EventSaid, "admin", "hello"); err != nil {
			t.Fatal(err)
		}
	}
	var messages, exits int
	before := int64(0)
	for {
		events, err := database.ListServerEvents(id, 500, before)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) == 0 {
			break
		}
		for _, e := range events {
			switch e.Kind {
			case database.EventSaid:
				messages++
			case database.EventExited:
				exits++
			}
		}
		before = events[len(events)-1].ID
	}
	if messages != 1000 || exits != 1 {
		t.Errorf("history holds %d messages and %d exits; want 1000 and 1", messages, exits)
	}
}
