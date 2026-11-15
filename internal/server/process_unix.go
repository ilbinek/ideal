//go:build !windows

package server

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// startProcess launches a server or headless client. output, when set, becomes
// the process's stdout and stderr: the process gets the file itself, not a pipe
// that Ideal copies from. Its log therefore keeps being written while Ideal is
// down or busy, and a full disk or a closed terminal on Ideal's side cannot
// stall or kill it. With no output file, what it prints is discarded.
func startProcess(binary string, args []string, workDir string, output *os.File, extraEnv []string) (*managedProc, error) {
	cmd := exec.Command(binary, args...)
	cmd.Dir = workDir
	if len(extraEnv) > 0 {
		// Ideal's own environment plus what this process is to know besides.
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	if output != nil {
		cmd.Stdout = output
		cmd.Stderr = output
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return newSpawnedProc(cmd), nil
}

// exitSignalName returns the name of the signal that ended a process, or "" if
// it exited by itself.
func exitSignalName(state *os.ProcessState) string {
	ws, ok := state.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return ""
	}
	if name := unix.SignalName(ws.Signal()); name != "" {
		return name
	}
	return fmt.Sprintf("signal %d", int(ws.Signal()))
}

func stopProcess(pid int) error {
	// Kill the process group
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
			return err
		}
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if !processRunning(pid) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !processRunning(pid) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// gracefulCloseSignal asks Arma to shut down. Reports suggest SIGINT is its clean
// path and that SIGTERM ends it immediately, but this isn't documented, so check it
// against a real server if shutdowns misbehave.
const gracefulCloseSignal = syscall.SIGINT

// closeProcess asks a server to exit, reporting whether the signal was delivered.
func closeProcess(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(-pid, gracefulCloseSignal); err != nil {
		return syscall.Kill(pid, gracefulCloseSignal) == nil
	}
	return true
}

// killProcess ends a process group immediately.
func killProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if !processRunning(pid) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("process %d did not exit after kill", pid)
}

func osFindProcess(pid int) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	err := syscall.Kill(pid, 0)
	return err == nil, nil
}

// processIsZombie reports whether pid exists only as an unreaped zombie.
func processIsZombie(pid int) bool {
	if pid <= 0 {
		return false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	// /proc/pid/stat: pid (comm) state ...
	s := string(data)
	i := strings.LastIndex(s, ")")
	if i < 0 || i+2 >= len(s) {
		return false
	}
	return s[i+2] == 'Z'
}
