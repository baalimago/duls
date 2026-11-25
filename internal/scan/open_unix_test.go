//go:build unix

package scan_test

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/baalimago/duls/internal/scan"
)

// TestOpenRegularRefusesWhatIsNotAFile proves a path swapped for a symlink, a
// FIFO, a socket or a directory is refused at once and never waited on, and a
// regular file opens.
func TestOpenRegularRefusesWhatIsNotAFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(dir, "sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := os.Mkdir(filepath.Join(dir, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := scan.OpenRegular(file)
	if err != nil {
		t.Fatalf("a regular file: %v", err)
	}
	_ = opened.Close()
	for _, name := range []string{"link", "fifo", "sock", "dir", "file/below"} {
		if f, err := scan.OpenRegular(filepath.Join(dir, name)); !errors.Is(err, scan.ErrNotRegular) {
			if f != nil {
				_ = f.Close()
			}
			t.Errorf("%s: error = %v, want ErrNotRegular", name, err)
		}
	}
	if _, err := scan.OpenRegular(filepath.Join(dir, "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing path: error = %v, want ErrNotExist", err)
	}
}

// TestRelistRefusesADirectoryThatChanged proves the count and the content
// pass list only a directory the walk listed: a directory swapped for a
// file, a symlink or a FIFO, one removed, and one whose entries changed are
// ErrChanged, and an unchanged one lists its entries.
func TestRelistRefusesADirectoryThatChanged(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"same", "file", "link", "fifo", "gone", "grown"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, d, "a.txt"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	dirs := map[string]scan.Dir{}
	for _, d := range snap.Dirs {
		dirs[d.Path] = d
	}
	swap := func(name string, make func(string) error) {
		path := filepath.Join(root, name)
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if make != nil {
			if err := make(path); err != nil {
				t.Fatal(err)
			}
		}
	}
	swap("file", func(p string) error { return os.WriteFile(p, []byte("x"), 0o644) })
	swap("link", func(p string) error { return os.Symlink(filepath.Join(root, "same"), p) })
	swap("fifo", func(p string) error { return syscall.Mkfifo(p, 0o644) })
	swap("gone", nil)
	if err := os.WriteFile(filepath.Join(root, "grown", "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(root, "grown"), old, old); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"file", "link", "fifo", "gone", "grown"} {
		if _, err := scan.Relist(root, dirs[name]); !errors.Is(err, scan.ErrChanged) {
			t.Errorf("Relist(%s) = %v, want ErrChanged", name, err)
		}
	}
	entries, err := scan.Relist(root, dirs["same"])
	if err != nil || len(entries) != 1 || entries[0].Name() != "a.txt" {
		t.Fatalf("Relist(same) = %+v, %v; want a.txt", entries, err)
	}
	if info, err := entries[0].Info(); err != nil || info.Size() != 2 {
		t.Fatalf("Info(a.txt) = %v, %v; want 2 bytes", info, err)
	}
	if _, err := scan.Relist(filepath.Join(root, "gone"), dirs["same"]); !errors.Is(err, scan.ErrChanged) {
		t.Fatalf("Relist below a root that is gone = %v, want ErrChanged", err)
	}
}
