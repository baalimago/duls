package scan

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrChanged is a directory that is no longer the one the walk listed: gone,
// refused, swapped for a file or a symlink, or with entries changed since, by
// its witness.
var ErrChanged = errors.New("directory changed since the walk")

// Relist lists a directory of the walk's snapshot below root again, and only
// while it is the directory the walk listed: anything else is ErrChanged,
// which the count and the content pass state as a fact, never as a failure.
// It opens the directory in one call as "path/.", which the kernel resolves
// only through a directory, so a FIFO swapped in for it is never waited on, and
// inside an os.Root, so reading it stats every entry through the directory
// itself (fstatat): each entry's Info is that stat, taken once, and no entry
// stat leaves the directory. The directory's witness (device and inode first)
// proves it is the one the walk listed below root, wherever a swapped path led
// (architecture/scan.md).
func Relist(root string, dir Dir) ([]fs.DirEntry, error) {
	file, err := os.OpenInRoot(filepath.Join(root, filepath.FromSlash(dir.Path))+"/.", ".")
	if err != nil {
		return nil, fmt.Errorf("scan: relist %q: %w: %w", dir.Path, ErrChanged, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.IsDir() || WitnessOf(info) != dir.Witness {
		return nil, fmt.Errorf("scan: relist %q: %w", dir.Path, ErrChanged)
	}
	entries, err := sortedEntries(file)
	if err != nil {
		return nil, fmt.Errorf("scan: relist %q: %w: %w", dir.Path, ErrChanged, err)
	}
	return entries, nil
}
