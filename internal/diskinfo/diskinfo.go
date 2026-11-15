// Package diskinfo answers how much room there is and how much something
// takes, and keeps downloads from filling the disk.
package diskinfo

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sync"

	"github.com/shirou/gopsutil/v4/disk"
)

// Free reports free and total bytes of the disk that holds path.
func Free(path string) (free, total uint64, err error) {
	usage, err := disk.Usage(path)
	if err != nil {
		return 0, 0, err
	}
	return usage.Free, usage.Total, nil
}

// DirSize adds up the sizes of the regular files under path. Links are not
// followed: a link costs nothing here, and what it points at is counted where
// it lives. A path that does not exist has size 0. Files that vanish or cannot
// be read while walking are skipped.
func DirSize(path string) (int64, error) {
	var total int64
	err := filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total, err
}

// FormatBytes writes a size the way a person reads it.
func FormatBytes(b uint64) string {
	const gib = 1 << 30
	switch {
	case b >= 1<<40:
		return fmt.Sprintf("%.1f TB", float64(b)/(1<<40))
	case b >= gib:
		return fmt.Sprintf("%.1f GB", float64(b)/gib)
	case b >= 1<<20:
		return fmt.Sprintf("%d MB", b/(1<<20))
	default:
		return fmt.Sprintf("%d kB", (b+1023)/1024)
	}
}

// ErrNoSpace is matched, with errors.Is, by the error of a download that was
// not started because the disk would get too full.
var ErrNoSpace = errors.New("not enough disk space")

// NoSpaceError says why a download was not started.
type NoSpaceError struct {
	// Need is what the download would write.
	Need uint64
	// Free is what the disk has left.
	Free uint64
	// Reserve is what is to stay free whatever happens.
	Reserve uint64
	// Pending is what the downloads already running have yet to write.
	Pending uint64
}

func (e *NoSpaceError) Error() string {
	msg := fmt.Sprintf("not enough disk space: %s needed, %s free", FormatBytes(e.Need), FormatBytes(e.Free))
	if e.Need == 0 {
		msg = fmt.Sprintf("not enough disk space: only %s free", FormatBytes(e.Free))
	}
	if e.Pending > 0 {
		msg += fmt.Sprintf(", %s of that spoken for by downloads that are running", FormatBytes(e.Pending))
	}
	if e.Reserve > 0 {
		msg += fmt.Sprintf(" (%s are kept free)", FormatBytes(e.Reserve))
	}
	return msg
}

func (e *NoSpaceError) Is(target error) bool { return target == ErrNoSpace }

// Guard admits downloads only while the disk keeps its reserve. Several
// downloads run side by side, so what the running ones have yet to write is
// counted against a new one: each would fit alone, all together might not.
type Guard struct {
	mu sync.Mutex
	// path names the disk; reserve is how much of it stays free. Both are
	// asked each time, so a changed setting counts at once.
	path    func() string
	reserve func() uint64
	// free reads the disk; tests replace it.
	free    func(path string) (free, total uint64, err error)
	flights map[string]*flight
}

type flight struct {
	need      uint64
	remaining uint64
}

// NewGuard makes a guard for the disk path names, keeping reserve bytes free.
func NewGuard(path func() string, reserve func() uint64) *Guard {
	return &Guard{path: path, reserve: reserve, free: Free, flights: map[string]*flight{}}
}

// Admit asks whether a download that will write need bytes may start, and
// counts it as running if so. key names the download for Progress and
// Release. A need of 0 stands for "unknown": such a download is admitted as
// long as the reserve itself is intact.
//
// When the disk cannot be read, the download is admitted: not knowing is no
// reason to stop every download.
func (g *Guard) Admit(key string, need uint64) error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	free, _, err := g.free(g.path())
	if err == nil {
		var pending uint64
		for k, f := range g.flights {
			if k != key {
				pending += f.remaining
			}
		}
		reserve := g.reserve()
		if need+pending+reserve > free {
			return &NoSpaceError{Need: need, Free: free, Reserve: reserve, Pending: pending}
		}
	}
	g.flights[key] = &flight{need: need, remaining: need}
	return nil
}

// Progress tells the guard how far a running download is, as a fraction
// between 0 and 1. What it has written already shows in the disk's free space
// and no longer has to be held back for it.
func (g *Guard) Progress(key string, fraction float64) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	f := g.flights[key]
	if f == nil {
		return
	}
	fraction = min(max(fraction, 0), 1)
	// Subtracting what is written, rather than scaling by what is left, keeps
	// a rounding error from letting the remainder come out a little short.
	written := min(uint64(float64(f.need)*fraction), f.need)
	f.remaining = f.need - written
}

// Release forgets a download that has ended, however it ended.
func (g *Guard) Release(key string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.flights, key)
}
