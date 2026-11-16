package server

import (
	"os"
	"testing"
	"time"
)

// Two readers with a rhythm of their own must not shorten each other's
// interval: each sampler measures a process's CPU since it last looked itself.
func TestProcSamplersDoNotShareTheirLastLook(t *testing.T) {
	pid := os.Getpid()
	a, b := NewProcSampler(), NewProcSampler()

	if m := a.Sample(pid); m == nil || m.MemoryBytes == 0 {
		t.Fatalf("this process could not be sampled: %+v", m)
	}
	a.mu.Lock()
	first := a.cache[pid].at
	a.mu.Unlock()

	time.Sleep(20 * time.Millisecond)
	if m := b.Sample(pid); m == nil {
		t.Fatal("the second sampler could not sample")
	}
	a.mu.Lock()
	after := a.cache[pid].at
	a.mu.Unlock()
	if !after.Equal(first) {
		t.Fatal("a sample by another sampler moved this one's last look")
	}

	if a.Sample(0) != nil || a.Sample(-5) != nil {
		t.Error("a process id that is none was sampled")
	}

	// A process that was not sampled since the last Prune is forgotten at
	// the next one.
	a.Prune()
	a.Prune()
	a.mu.Lock()
	_, kept := a.cache[pid]
	a.mu.Unlock()
	if kept {
		t.Error("a process that is no longer sampled stays in the sampler")
	}
}
