package scan

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// ErrNotRegular reports a path that no longer names a regular file: since
// the walk it became a symlink, a FIFO, a socket, a device or a directory.
// Such a file is missed, never read and never waited on (architecture/scan.md).
var ErrNotRegular = errors.New("not a regular file")

// regular keeps an open file only when it is a regular file.
func regular(file *os.File) (*os.File, error) {
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, fmt.Errorf("scan: open %s: %w: %s", file.Name(), ErrNotRegular, info.Mode().Type())
	}
	return file, nil
}

// dirEntries reads an open directory whole, sorted by name as os.ReadDir
// sorts, and refuses a file that is not a directory with ErrChanged.
func dirEntries(file *os.File) ([]fs.DirEntry, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("scan: open %s: %w: %s", file.Name(), ErrChanged, info.Mode().Type())
	}
	return sortedEntries(file)
}

// sortedEntries reads an open directory whole, sorted by name.
func sortedEntries(file *os.File) ([]fs.DirEntry, error) {
	entries, err := file.ReadDir(-1)
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err
}
