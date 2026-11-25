package inspect

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func TestDestinationAndRelative(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		dest string
		path string
		ok   bool
	}{
		{"a.md)", "a.md", true},
		{"a.md \"title\")", "a.md", true},
		{"<a b.md>)", "a b.md", true},
		{"<unclosed", "", false},
		{"a%20b.md)", "a b.md", true},
		{"a%zz.md)", "a%zz.md", true},
		{"sub/a.md#part)", "sub/a.md", true},
		{"a.md?x=1)", "a.md", true},
		{"#part)", "", false},
		{"/abs.md)", "", false},
		{"//host/a.md)", "", false},
		{"https://example.com)", "", false},
		{"mailto:x@y)", "", false},
		{"c++:x)", "", false},
		{"3d:x.md)", "3d:x.md", true},
		{")", "", false},
		{"bare", "bare", true},
	} {
		path, ok := relative(destination(tt.dest))
		if path != tt.path || ok != tt.ok {
			t.Errorf("relative(destination(%q)) = %q, %v; want %q, %v", tt.dest, path, ok, tt.path, tt.ok)
		}
	}
}

func TestLineRules(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		line string
		task bool
	}{
		{"- [ ] open", true},
		{"* [ ]", true},
		{"+ [ ]\r\n", true},
		{"- [x] done", false},
		{"- [ ]x", false},
		{"1. [ ] numbered", false},
		{"- []", false},
	} {
		if got := openTask(tt.line); got != tt.task {
			t.Errorf("openTask(%q) = %v, want %v", tt.line, got, tt.task)
		}
	}
	for line, want := range map[string]string{"```go": "```", "~~~~": "~~~~", "``": "", "text": ""} {
		if got := fenceMarker(line); got != want {
			t.Errorf("fenceMarker(%q) = %q, want %q", line, got, want)
		}
	}
	for line, want := range map[string]string{
		"a `[x](y)` b": "a  b", "no code": "no code", "open `[x](y)": "open ", "``": "",
	} {
		if got := withoutCode(line); got != want {
			t.Errorf("withoutCode(%q) = %q, want %q", line, got, want)
		}
	}
	for rel, want := range map[string]bool{"README.md": true, "a/index.markdown": true, "a/readme.txt": false, "notes.md": false} {
		if got := entryNote(rel); got != want {
			t.Errorf("entryNote(%q) = %v, want %v", rel, got, want)
		}
	}
}

// TestReaderCountsNotes proves the reader counts words over the whole stream,
// and links, broken links and open tasks outside fenced code; a line longer
// than its buffer opens a task only with its first piece.
func TestReaderCountsNotes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"n/there.md", "n/pic.png", "n/self.md"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	long := strings.Repeat("- [ ] tasks two ", 30)
	content := strings.Join([]string{
		"# Title words",
		"- [ ] open task with [a link](there.md)",
		"  * [ ] nested",
		"[ref]: gone.md",
		"![pic](pic.png) [web](https://x.y) [up](../../out.md) [self](self.md) [frag](#top) [no](nope/x.md)",
		"`[code](gone.md)`",
		"~~~",
		"- [ ] [fenced](gone.md)",
		"```",
		"~~~~",
		long,
		"last",
	}, "\n")
	links := resolver(openRoot(t, root))
	r := reader{links: links, dir: "n", self: "n/self.md", markdown: true}
	got, err := r.read(bufio.NewReaderSize(strings.NewReader(content), 128))
	if err != nil {
		t.Fatal(err)
	}
	if got.links != 5 || got.broken != 2 || got.tasks != 3 {
		t.Fatalf("prose = %+v, want 5 links, 2 broken, 3 open tasks", got)
	}
	if want := []string{"n/there.md"}; !reflect.DeepEqual(got.targets, want) {
		t.Fatalf("targets = %v, want %v", got.targets, want)
	}
	if want := int64(len(strings.Fields(content))); got.words != want {
		t.Fatalf("words = %d, want %d", got.words, want)
	}
	plain := reader{links: links, dir: "", markdown: false}
	got, err = plain.read(bufio.NewReader(strings.NewReader("[x](gone.md) two\n")))
	if err != nil || got.links != 0 || got.words != 2 {
		t.Fatalf("plain text = %+v, %v; want 2 words and no link", got, err)
	}
	failing := reader{links: links}
	if _, err := failing.read(bufio.NewReader(iotest.ErrReader(errors.New("boom")))); err == nil {
		t.Fatal("a read failure is not an error")
	}
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

// TestResolverStaysInsideTheRoot proves a link check stops at the first
// symlink on the way, inside the root or not, and never reads past it: such a
// link is unchecked, neither broken nor fine.
func TestResolverStaysInsideTheRoot(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"docs/a.md", "file.md"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"docs/out": outside, "docs/in": filepath.Join(dir, "docs"), "alias.md": filepath.Join(dir, "file.md")} {
		if err := os.Symlink(to, filepath.Join(dir, filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
	}
	check := resolver(openRoot(t, dir))
	for rel, want := range map[string]target{
		"docs/a.md":          present,
		".":                  present,
		"docs/gone.md":       missing,
		"gone/a.md":          missing,
		"file.md/x.md":       missing,
		"docs/out/secret.md": unchecked,
		"docs/in/a.md":       unchecked,
		"alias.md":           unchecked,
	} {
		if got := check(rel); got != want {
			t.Errorf("check(%q) = %d, want %d", rel, got, want)
		}
	}
	if got := resolver(nil)("docs/a.md"); got != unchecked {
		t.Errorf("without a root = %d, want unchecked", got)
	}
}

// TestPairedNamesTheSourceATestCovers proves a test file pairs with the source
// whose stem it starts with, the longest one, and a directory without a test
// file holds none.
func TestPairedNamesTheSourceATestCovers(t *testing.T) {
	t.Parallel()
	pairs, tests := paired([]string{
		"kind.go", "kind_internal_test.go", "a.go", "a_b.go", "a_b_test.go",
		"text.go", "text_test.go", "state.go", "doc.md", "zz_extra_test.go",
	})
	want := map[string]string{"kind_internal_test.go": "kind.go", "a_b_test.go": "a_b.go", "text_test.go": "text.go"}
	if !reflect.DeepEqual(pairs, want) || !tests {
		t.Fatalf("paired = %v, %v; want %v and a test file", pairs, tests, want)
	}
	if sources, tests := paired([]string{"main.go", "util.go"}); len(sources) != 0 || tests {
		t.Fatalf("paired = %v, %v; want none", sources, tests)
	}
}
