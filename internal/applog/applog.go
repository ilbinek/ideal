// Package applog keeps Ideal's own log, which used to go to the console and
// nowhere else. Everything written through the standard log package still goes
// to stderr, and is also kept in memory for the web UI and in a rotating file
// under the data folder. Secrets are removed on the way in, since the log can
// now be read in a browser and ends up in files that get attached to bug reports.
package applog

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	// ringLines is how many recent lines are kept in memory for the UI.
	ringLines = 5000
	// maxLineLen bounds one kept line; longer ones are cut.
	maxLineLen = 4000

	fileName = "ideal.log"
	// maxFileSize is when the log file is rotated; keepFiles is how many old
	// ones stay beside it (ideal.1.log is the most recent of them).
	maxFileSize = 5 << 20
	keepFiles   = 5
	// minSecretLen keeps short settings values, which could be ordinary words,
	// from being blanked out everywhere.
	minSecretLen = 6
)

// Line is one line of the log, numbered so a reader can ask for what is new.
type Line struct {
	Seq  int64  `json:"seq"`
	Text string `json:"text"`
}

// Log captures log output. The zero value is not usable; see New.
type Log struct {
	mu      sync.Mutex
	lines   []Line // ring, oldest first once full
	next    int    // index in lines the next line goes to
	full    bool
	seq     int64
	partial []byte

	dir     string
	file    *os.File
	size    int64
	maxSize int64

	secrets []string
}

// New returns a log that keeps lines in memory only until OpenFile is called.
func New() *Log {
	return &Log{lines: make([]Line, ringLines), maxSize: maxFileSize}
}

// Default is the process-wide log, fed by the standard log package after Install.
var Default = New()

// Install routes the standard log package through Default: to stderr as before,
// into memory, and into dir/ideal.log. A log file that cannot be opened is
// reported and otherwise ignored, because Ideal must still start.
func Install(dir string) {
	if err := Default.OpenFile(dir); err != nil {
		fmt.Fprintf(os.Stderr, "[IDEAL] cannot write the log file in %s: %v\n", dir, err)
	}
	log.SetOutput(Default.Tee(os.Stderr))
}

// Tee returns a writer that passes what it is given to out and to the log, with
// secrets removed from both.
func (l *Log) Tee(out io.Writer) io.Writer { return &tee{log: l, out: out} }

type tee struct {
	log *Log
	out io.Writer
}

// Write never reports an error: a log line that cannot be kept must not make the
// log package complain into itself.
func (t *tee) Write(p []byte) (int, error) {
	clean := t.log.Redact(string(p))
	_, _ = io.WriteString(t.out, clean)
	t.log.add(clean)
	return len(p), nil
}

// OpenFile starts writing the log to dir/ideal.log as well, creating dir.
func (l *Log) OpenFile(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dir = dir
	return l.openLocked()
}

func (l *Log) openLocked() error {
	path := filepath.Join(l.dir, fileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.file, l.size = f, info.Size()
	return nil
}

// Close stops writing to the log file. Lines are still kept in memory.
func (l *Log) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
}

func rotatedName(n int) string { return fmt.Sprintf("ideal.%d.log", n) }

// rotateLocked moves ideal.log to ideal.1.log, shifting older files up and
// dropping the oldest. The names end in .log so one pattern covers them all.
func (l *Log) rotateLocked() {
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
	_ = os.Remove(filepath.Join(l.dir, rotatedName(keepFiles)))
	for n := keepFiles - 1; n >= 1; n-- {
		_ = os.Rename(filepath.Join(l.dir, rotatedName(n)), filepath.Join(l.dir, rotatedName(n+1)))
	}
	_ = os.Rename(filepath.Join(l.dir, fileName), filepath.Join(l.dir, rotatedName(1)))
	// If reopening fails the file stays closed and lines are kept in memory only.
	_ = l.openLocked()
}

// add stores text, which may hold several lines or end in the middle of one.
func (l *Log) add(text string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file != nil {
		if l.size+int64(len(text)) > l.maxSize && l.size > 0 {
			l.rotateLocked()
		}
		if l.file != nil {
			n, _ := l.file.WriteString(text)
			l.size += int64(n)
		}
	}

	data := append(append([]byte(nil), l.partial...), text...)
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		l.pushLocked(strings.TrimRight(string(data[:i]), "\r"))
		data = data[i+1:]
	}
	l.partial = data
}

func (l *Log) pushLocked(text string) {
	if r := []rune(text); len(r) > maxLineLen {
		text = string(r[:maxLineLen-1]) + "…"
	}
	l.seq++
	l.lines[l.next] = Line{Seq: l.seq, Text: text}
	l.next++
	if l.next == len(l.lines) {
		l.next, l.full = 0, true
	}
}

// Lines returns up to limit of the lines numbered above after, oldest first,
// and the number of the newest line there is. With after 0 it returns the most
// recent limit lines. A reader that fell further behind than the memory holds
// gets what is still there.
func (l *Log) Lines(after int64, limit int) (lines []Line, latest int64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	count := l.next
	start := 0
	if l.full {
		count, start = len(l.lines), l.next
	}
	if limit <= 0 || limit > count {
		limit = count
	}
	out := make([]Line, 0, limit)
	for i := 0; i < count; i++ {
		line := l.lines[(start+i)%len(l.lines)]
		if line.Seq > after {
			out = append(out, line)
		}
	}
	if len(out) > limit {
		if after == 0 {
			out = out[len(out)-limit:] // the newest
		} else {
			out = out[:limit] // the next ones in order; the reader asks again
		}
	}
	return out, l.seq
}

// Files returns the log files that exist, oldest first, ending with the current one.
func (l *Log) Files() []string {
	l.mu.Lock()
	dir := l.dir
	l.mu.Unlock()
	if dir == "" {
		return nil
	}
	var files []string
	for n := keepFiles; n >= 1; n-- {
		path := filepath.Join(dir, rotatedName(n))
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			files = append(files, path)
		}
	}
	current := filepath.Join(dir, fileName)
	if info, err := os.Lstat(current); err == nil && info.Mode().IsRegular() {
		files = append(files, current)
	}
	return files
}

// --- redaction ---

// SetSecrets tells the log which values must never appear in it: passwords, API
// keys and webhook addresses from the settings. It replaces the previous list.
func (l *Log) SetSecrets(values ...string) {
	seen := map[string]bool{}
	var kept []string
	for _, v := range values {
		v = strings.TrimSpace(v)
		if len(v) < minSecretLen || seen[v] {
			continue
		}
		seen[v] = true
		kept = append(kept, v)
	}
	// Longest first, so a secret that contains another is replaced whole.
	sort.Slice(kept, func(i, j int) bool { return len(kept[i]) > len(kept[j]) })
	l.mu.Lock()
	l.secrets = kept
	l.mu.Unlock()
}

// Shapes of secrets that show up in log lines whatever their value: the Steam
// Web API key in a request address, a Discord webhook's token, and passwords
// handed to a downloader on its command line or printed as a setting.
var secretPatterns = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?i)([?&]key=)[0-9a-f]{16,}`), "${1}<redacted>"},
	{regexp.MustCompile(`(?i)(discord(?:app)?\.com/api/(?:v\d+/)?webhooks/\d+/)[\w-]+`), "${1}<redacted>"},
	{regexp.MustCompile(`(?i)(-(?:password|pass|pw)[= ])\S+`), "${1}<redacted>"},
	{regexp.MustCompile(`(?i)(\+login\s+\S+\s+)\S+`), "${1}<redacted>"},
	{regexp.MustCompile(`(?i)("?(?:password|passwd|secret|token|api_?key)"?\s*[:=]\s*"?)[^\s"',;]+`), "${1}<redacted>"},
}

// Redact returns text with the known secrets and anything shaped like one removed.
func (l *Log) Redact(text string) string {
	l.mu.Lock()
	secrets := l.secrets
	l.mu.Unlock()
	for _, s := range secrets {
		if strings.Contains(text, s) {
			text = strings.ReplaceAll(text, s, "<redacted>")
		}
	}
	for _, p := range secretPatterns {
		text = p.re.ReplaceAllString(text, p.with)
	}
	return text
}

// SetSecrets sets the secrets of the default log.
func SetSecrets(values ...string) { Default.SetSecrets(values...) }
