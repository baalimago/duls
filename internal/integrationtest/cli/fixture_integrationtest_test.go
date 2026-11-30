package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// write writes a fixture file of lines LF-terminated lines.
func write(t *testing.T, root, name string, lines int) {
	t.Helper()
	writeRaw(t, root, name, strings.Repeat("line\n", lines))
}

// writeRaw writes a fixture file with the exact content.
func writeRaw(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// outlineFiles is the six-file tree the outline scenarios expect, by path.
var outlineFiles = map[string]string{
	"README.md":     strings.Repeat("line\n", 20),
	"meetings/a.md": strings.Repeat("line\n", 10),
	"meetings/b.md": strings.Repeat("line\n", 10),
	"meetings/c.md": strings.Repeat("line\n", 10),
	"people/ana.md": strings.Repeat("line\n", 17),
	"people/ben.md": strings.Repeat("line\n", 17),
}

// fixture is the outline tree in a fresh directory.
func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range outlineFiles {
		writeRaw(t, root, name, body)
	}
	return root
}

// wide writes dirs directories of files two-line files: enough work that a
// styled run outlives the frame trigger (README I12).
func wide(t *testing.T, dirs, files int) string {
	t.Helper()
	root := t.TempDir()
	for d := range dirs {
		dir := filepath.Join(root, "d"+strconv.Itoa(d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for f := range files {
			path := filepath.Join(dir, "f"+strconv.Itoa(f)+".md")
			if err := os.WriteFile(path, []byte("a\nb\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

// nest writes dirs directories of sub subdirectories of files files: enough
// depth that a styled run draws rows whose subtrees are still open.
func nest(t *testing.T, dirs, sub, files int) string {
	t.Helper()
	root := t.TempDir()
	for d := range dirs {
		for s := range sub {
			dir := filepath.Join(root, "d"+strconv.Itoa(d), "s"+strconv.Itoa(s))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for f := range files {
				path := filepath.Join(dir, "f"+strconv.Itoa(f)+".png")
				if err := os.WriteFile(path, []byte("p"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	return root
}

// cacheRoot is an isolated store root that never sits under a fixture
// (README I10).
func cacheRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "cache")
}

// storeFiles lists the regular files under dir, and is empty when dir does not
// exist.
func storeFiles(t *testing.T, dir string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !entry.IsDir() {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("list %s: %v", dir, err)
	}
	return found
}

// lineWith returns the first line of s that contains substr.
func lineWith(t *testing.T, s, substr string) string {
	t.Helper()
	for line := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
		if strings.Contains(line, substr) {
			return line
		}
	}
	t.Fatalf("no line contains %q:\n%s", substr, s)
	return ""
}
