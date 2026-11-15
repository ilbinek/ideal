package server

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	// How much of the log a crash summary keeps.
	exitTailLines   = 40
	exitTailBytes   = 16 * 1024
	exitTailLineMax = 400
	exitMaxDumps    = 10
)

// ExitSummary describes how a server process ended when nobody asked it to: what
// the operating system reported, the last lines of its log, and any crash dumps
// it left. It is stored with the History entry and shown with the problem, so
// the admin does not have to go looking for the right log file first.
type ExitSummary struct {
	// ExitCode is nil when Ideal could not read it (see Reason).
	ExitCode *int `json:"exitCode,omitempty"`
	// Signal is the signal that killed the process, e.g. "SIGSEGV". Unix only.
	Signal string `json:"signal,omitempty"`
	// Reason says in words how the process ended.
	Reason    string `json:"reason"`
	UptimeSec int64  `json:"uptimeSec"`
	// LogFile is the name of the log that LogTail was read from.
	LogFile string   `json:"logFile,omitempty"`
	LogTail []string `json:"logTail,omitempty"`
	// Dumps are the names of crash dump files written during this run.
	Dumps []string `json:"dumps,omitempty"`
}

// Detail is the one-line form for the History list.
func (s *ExitSummary) Detail() string {
	if s == nil {
		return ""
	}
	detail := s.Reason
	switch n := len(s.Dumps); {
	case n == 1:
		detail += ", 1 crash dump written"
	case n > 1:
		detail += fmt.Sprintf(", %d crash dumps written", n)
	}
	return detail
}

// Excerpt returns the last lines of the log that fit in max characters, for a
// notice with little room.
func (s *ExitSummary) Excerpt(max int) string {
	if s == nil || len(s.LogTail) == 0 {
		return ""
	}
	var kept []string
	used := 0
	for i := len(s.LogTail) - 1; i >= 0; i-- {
		line := s.LogTail[i]
		if used+len(line)+1 > max {
			break
		}
		kept = append(kept, line)
		used += len(line) + 1
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	return strings.Join(kept, "\n")
}

var signalMeanings = map[string]string{
	"SIGSEGV": "invalid memory access",
	"SIGBUS":  "invalid memory access",
	"SIGABRT": "it aborted itself",
	"SIGILL":  "illegal instruction",
	"SIGFPE":  "arithmetic error",
	"SIGKILL": "killed outright, often by the system running out of memory",
	"SIGTERM": "something asked it to terminate",
	"SIGINT":  "something interrupted it",
	"SIGHUP":  "its terminal went away",
	"SIGPIPE": "it wrote to a closed pipe",
}

// Signals by number, for an exit code of 128+n that a shell or container
// reports when the process inside was killed by signal n.
var signalNumbers = map[int]string{
	1: "SIGHUP", 2: "SIGINT", 4: "SIGILL", 6: "SIGABRT", 7: "SIGBUS", 8: "SIGFPE",
	9: "SIGKILL", 11: "SIGSEGV", 13: "SIGPIPE", 15: "SIGTERM",
}

// Windows reports a crash as an exit code that is really an NTSTATUS value.
var ntStatusMeanings = map[uint32]string{
	0xC0000005: "access violation",
	0xC0000017: "out of memory",
	0xC000001D: "illegal instruction",
	0xC0000094: "integer division by zero",
	0xC00000FD: "stack overflow",
	0xC0000135: "a required DLL was not found",
	0xC000013A: "closed from its console",
	0xC0000142: "a DLL failed to initialize",
	0xC0000374: "heap corruption",
	0xC0000409: "stack buffer overrun",
	0xC000041D: "unhandled exception in a callback",
	0x40010004: "terminated by a debugger",
	// What a process is given when another program ends it, as Task Manager's
	// "End task" or PowerShell's Stop-Process do.
	0xFFFFFFFF: "ended from outside by another program",
}

func signalReason(name string) string {
	if meaning := signalMeanings[name]; meaning != "" {
		return fmt.Sprintf("killed by %s (%s)", name, meaning)
	}
	return "killed by " + name
}

// describeExit puts an exit status into words. goos is runtime.GOOS; it is a
// parameter so both platforms' readings can be tested anywhere.
func describeExit(goos string, code int, hasCode bool, signal string) string {
	if signal != "" {
		return signalReason(signal)
	}
	if !hasCode {
		return "how it ended is not known: Ideal could not read its exit code"
	}
	if code == 0 {
		return "exit code 0: it shut down by itself"
	}
	if goos == "windows" {
		status := uint32(code)
		if meaning := ntStatusMeanings[status]; meaning != "" {
			return fmt.Sprintf("exit code 0x%08X (%s)", status, meaning)
		}
		if status >= 0x80000000 {
			return fmt.Sprintf("exit code 0x%08X", status)
		}
		return fmt.Sprintf("exit code %d", code)
	}
	if name := signalNumbers[code-128]; name != "" {
		return fmt.Sprintf("exit code %d: %s", code, signalReason(name))
	}
	return fmt.Sprintf("exit code %d", code)
}

// exitLogTail returns the last lines of the first of paths that has any content.
func exitLogTail(paths ...string) (file string, lines []string) {
	seen := map[string]bool{}
	for _, path := range paths {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		content, _, err := ReadLogTail(path, exitTailBytes)
		if err != nil {
			continue
		}
		lines = lastLines(content, exitTailLines, exitTailLineMax)
		if len(lines) > 0 {
			return filepath.Base(path), lines
		}
	}
	return "", nil
}

// lastLines splits text into lines, drops blank ones, cuts over-long ones and
// keeps the last max.
func lastLines(text string, max, maxLen int) []string {
	// A UTF-8 byte order mark, when the excerpt starts at the top of an RPT.
	text = strings.TrimPrefix(text, "\xEF\xBB\xBF")
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r \t")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if r := []rune(line); len(r) > maxLen {
			line = string(r[:maxLen-1]) + "…"
		}
		lines = append(lines, strings.ToValidUTF8(line, "?"))
	}
	if len(lines) > max {
		lines = lines[len(lines)-max:]
	}
	return lines
}

func isCrashDumpName(name string) bool {
	lower := strings.ToLower(name)
	switch filepath.Ext(lower) {
	case ".mdmp", ".bidmp", ".dmp":
		return true
	}
	return lower == "core" || strings.HasPrefix(lower, "core.")
}

// findCrashDumps lists crash dump files in dirs that were written since the
// server started. It looks only at the folders themselves, not below them.
func findCrashDumps(since time.Time, dirs ...string) []string {
	found := map[string]bool{}
	seenDir := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" || seenDir[dir] {
			continue
		}
		seenDir[dir] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !isCrashDumpName(entry.Name()) {
				continue
			}
			info, err := entry.Info()
			// A second of slack: file times can be coarser than the clock.
			if err != nil || info.ModTime().Before(since.Add(-time.Second)) {
				continue
			}
			found[entry.Name()] = true
		}
	}
	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > exitMaxDumps {
		names = names[:exitMaxDumps]
	}
	return names
}

// summarizeExit gathers what is known about a server that exited on its own.
// logPaths are tried in order for the last lines; dumpDirs are searched for dumps.
func summarizeExit(proc *managedProc, startedAt, exitedAt time.Time, logPaths, dumpDirs []string) *ExitSummary {
	s := &ExitSummary{}
	code, hasCode := proc.exitCode()
	if hasCode {
		s.ExitCode = &code
	}
	s.Signal = proc.exitSignal()
	s.Reason = describeExit(runtime.GOOS, code, hasCode, s.Signal)
	if !startedAt.IsZero() && exitedAt.After(startedAt) {
		s.UptimeSec = int64(exitedAt.Sub(startedAt).Seconds())
	}
	s.LogFile, s.LogTail = exitLogTail(logPaths...)
	s.Dumps = findCrashDumps(startedAt, dumpDirs...)
	return s
}
