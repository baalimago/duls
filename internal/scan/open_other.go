//go:build !unix

package scan

import (
	"errors"
	"io/fs"
	"os"
)

// OpenRegular opens a file for reading and refuses anything that is not a
// regular file with ErrNotRegular. This platform has no O_NOFOLLOW or
// O_NONBLOCK, so the check runs after the open.
func OpenRegular(path string) (*os.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return regular(file)
}

// readDir lists a directory and refuses a path that is no longer one with
// ErrChanged. This platform has no O_NOFOLLOW, so the check runs after the
// open.
func readDir(path string) ([]fs.DirEntry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return dirEntries(file)
}

// vanished reports a path that is gone or no longer a directory.
func vanished(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrChanged)
}
