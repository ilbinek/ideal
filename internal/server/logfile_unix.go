//go:build !windows

package server

import (
	"fmt"
	"os"
	"syscall"
)

// openLogFile opens a log for reading. Every log read, download and live tail
// goes through it, so this is where a link is refused: the open itself does not
// follow one, and the opened file must be a regular file. Checking the open
// handle leaves no gap between the check and the read.
func openLogFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	return f, nil
}
