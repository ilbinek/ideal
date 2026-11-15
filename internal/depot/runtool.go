package depot

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

// ErrTool means an external download tool could not be started at all: it is
// not installed, or the path in Settings is wrong. That is not about the mod
// being downloaded, and every other download would fail the same way.
var ErrTool = errors.New("download tool cannot be started")

// pipeGrace is how long a cancelled tool's output is still read. Killing the
// tool ends its own process tree, but anything else that inherited its pipes
// would keep a read on them waiting for ever.
const pipeGrace = 5 * time.Second

// runTool starts an external download tool and hands each line of its output
// to onLine, stdout and stderr read side by side so neither can fill up and
// stall the tool. It returns only after both streams have ended and the
// process has exited, so nothing reports through onLine once it has returned.
// onLine is never called by two goroutines at once.
//
// Cancelling ctx kills the tool together with the processes it started; the
// error is then ctx's.
func runTool(ctx context.Context, name string, args []string, onLine func(line string)) error {
	cmd := exec.CommandContext(ctx, name, args...)
	prepareToolProcess(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%w: %v", ErrTool, err)
	}

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	read := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			mu.Lock()
			onLine(sc.Text())
			mu.Unlock()
		}
		// A line longer than the buffer stops the scanner. Keep emptying the
		// pipe, or the tool blocks on its next write.
		_, _ = io.Copy(io.Discard, r)
	}
	wg.Add(2)
	go read(stdout)
	go read(stderr)

	readingDone := make(chan struct{})
	go func() {
		select {
		case <-readingDone:
			return
		case <-ctx.Done():
		}
		timer := time.NewTimer(pipeGrace)
		defer timer.Stop()
		select {
		case <-readingDone:
		case <-timer.C:
			_ = stdout.Close()
			_ = stderr.Close()
		}
	}()

	// os/exec wants every read finished before Wait, which closes the pipes.
	wg.Wait()
	close(readingDone)
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// lastLine remembers the last line of a tool's output that says something, for
// the error message when the tool fails.
type lastLine struct{ text string }

func (l *lastLine) note(line string) {
	if line == "" {
		return
	}
	if len(line) > 200 {
		line = line[:200] + "…"
	}
	l.text = line
}

func (l *lastLine) suffix() string {
	if l.text == "" {
		return ""
	}
	return " (last output: " + l.text + ")"
}
