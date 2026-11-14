//go:build windows

package server

import (
	"fmt"
	"os"
	"syscall"
)

// fileFlagOpenReparsePoint makes CreateFile open a link itself instead of the
// file it points to.
const fileFlagOpenReparsePoint = 0x00200000

// openLogFile opens a log for reading while the game still has it open. Every
// log read, download and live tail goes through it, so this is where a link is
// refused: the open does not follow one, and what was opened must not be a link
// or a folder. Checking the open handle leaves no gap between check and read.
func openLogFile(path string) (*os.File, error) {
	pathUTF16, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(
		pathUTF16,
		syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL|fileFlagOpenReparsePoint,
		0,
	)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(handle), path)
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	// Not IsRegular: files kept in cloud storage report as irregular but are fine.
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		f.Close()
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	return f, nil
}
