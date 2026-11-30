//go:build unix

package scan

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// OpenRegular opens a regular file for reading without following a final
// symlink and without blocking on a FIFO, then refuses anything that is not a
// regular file with ErrNotRegular. A symlink (ELOOP), a socket (ENXIO) and a
// path whose directory became a file (ENOTDIR) are ErrNotRegular too.
func OpenRegular(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENXIO) || errors.Is(err, syscall.ENOTDIR) {
			return nil, fmt.Errorf("scan: open %s: %w: %w", path, ErrNotRegular, err)
		}
		return nil, err
	}
	return regular(file)
}

// readDir lists a directory without following a final symlink and without
// blocking on a FIFO swapped in for it: a path that is no longer a directory
// is ErrChanged.
func readDir(path string) ([]fs.DirEntry, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
			return nil, fmt.Errorf("scan: open %s: %w: %w", path, ErrChanged, err)
		}
		return nil, err
	}
	defer file.Close()
	return dirEntries(file)
}

// vanished reports a path that is gone or no longer a directory on its way:
// removed, or with a component swapped for a file or a symlink loop.
func vanished(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, syscall.ELOOP) || errors.Is(err, ErrChanged)
}
