package server

import (
	"os/exec"
	"sync/atomic"
	"time"
)

// managedProc is a child started by Ideal. A background Wait() reaps it so it
// cannot linger as a zombie after SIGKILL or a normal exit.
// Adopted orphans (Ideal restart) use a poller instead of cmd.Wait().
type managedProc struct {
	pid  int
	done <-chan struct{}

	// status is set once the process has been reaped. It stays nil for adopted
	// processes, because only the parent can read how a process ended.
	status atomic.Pointer[exitStatus]
}

// exitStatus is how a reaped process ended.
type exitStatus struct {
	code   int
	signal string // the signal that killed it, e.g. "SIGSEGV"; empty otherwise
}

// newSpawnedProc starts reaping cmd in the background.
func newSpawnedProc(cmd *exec.Cmd) *managedProc {
	done := make(chan struct{})
	p := &managedProc{pid: cmd.Process.Pid, done: done}
	go func() {
		defer close(done)
		_ = cmd.Wait()
		if cmd.ProcessState != nil {
			p.status.Store(&exitStatus{
				code:   cmd.ProcessState.ExitCode(),
				signal: exitSignalName(cmd.ProcessState),
			})
		}
	}()
	return p
}

// exitCode returns the process's exit code. Adopted processes never have one,
// because only the parent can read it. A process killed by a signal reports -1;
// see exitSignal.
func (p *managedProc) exitCode() (int, bool) {
	if p == nil {
		return 0, false
	}
	st := p.status.Load()
	if st == nil {
		return 0, false
	}
	return st.code, true
}

// exitSignal returns the name of the signal that killed the process, or "".
func (p *managedProc) exitSignal() string {
	if p == nil {
		return ""
	}
	if st := p.status.Load(); st != nil {
		return st.signal
	}
	return ""
}

func (p *managedProc) exited() bool {
	if p == nil {
		return true
	}
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// wait blocks until the process has been reaped or timeout elapses.
func (p *managedProc) wait(timeout time.Duration) bool {
	if p == nil {
		return true
	}
	if timeout <= 0 {
		<-p.done
		return true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.done:
		return true
	case <-timer.C:
		return false
	}
}

// adoptProcess tracks an already-running PID (e.g. after Ideal restart).
// It cannot reap the process as a parent; it only observes exit via polling.
func adoptProcess(pid int) *managedProc {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for processRunning(pid) {
			time.Sleep(500 * time.Millisecond)
		}
	}()
	return &managedProc{pid: pid, done: done}
}
