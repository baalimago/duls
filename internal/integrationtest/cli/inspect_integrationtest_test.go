package cli_test

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/baalimago/duls/internal/integrationtest/itest"
)

// inspectDoc is what a scenario reads of phase 3's facts.
type inspectDoc struct {
	Unreadable  int       `json:"unreadable"`
	Vanished    int       `json:"vanished"`
	SkippedDirs int       `json:"skippedDirs"`
	Kinds       []kindDoc `json:"kinds"`
	Duplicates  struct {
		Files    int   `json:"files"`
		Bytes    int64 `json:"bytes"`
		Exact    bool  `json:"exact"`
		Unhashed int   `json:"unhashed"`
		Groups   []struct {
			Bytes  int64    `json:"bytes"`
			SHA256 string   `json:"sha256"`
			Paths  []string `json:"paths"`
			More   int      `json:"more"`
		} `json:"groups"`
		GroupsMore int `json:"groupsMore"`
		Where      []struct {
			Path  string `json:"path"`
			Files int    `json:"files"`
			Bytes int64  `json:"bytes"`
		} `json:"where"`
		WhereMore int `json:"whereMore"`
	} `json:"duplicates"`
	Notes    []noteDoc    `json:"notes"`
	Activity *activityDoc `json:"activity"`
}

type kindDoc struct {
	Kind       string `json:"kind"`
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	Share      int    `json:"share"`
	Extensions []struct {
		Ext   string `json:"ext"`
		Files int    `json:"files"`
	} `json:"extensions"`
	ExtensionsMore int `json:"extensionsMore"`
	Facts          *struct {
		Pixels *struct {
			Decoded int            `json:"decoded"`
			Min     *dimensionsDoc `json:"min"`
			Max     *dimensionsDoc `json:"max"`
		} `json:"pixels"`
		Zip *struct {
			Archives      int    `json:"archives"`
			Entries       *int   `json:"entries"`
			UnpackedBytes *int64 `json:"unpackedBytes"`
		} `json:"zip"`
		Words *struct {
			Files int    `json:"files"`
			Words *int64 `json:"words"`
		} `json:"words"`
		Markdown *struct {
			Files          int  `json:"files"`
			Links          int  `json:"links"`
			BrokenLinks    int  `json:"brokenLinks"`
			UncheckedLinks int  `json:"uncheckedLinks"`
			OpenTasks      int  `json:"openTasks"`
			Unlinked       *int `json:"unlinked"`
		} `json:"markdown"`
		Go *goDoc `json:"go"`
	} `json:"facts"`
}

type goDoc struct {
	Modules  int `json:"modules"`
	Packages int `json:"packages"`
	Untested int `json:"untested"`
	Files    int `json:"files"`
	Paired   int `json:"paired"`
}

type dimensionsDoc struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type noteDoc struct {
	Kind     string `json:"kind"`
	Quantity int64  `json:"quantity"`
	Unit     string `json:"unit"`
	What     string `json:"what"`
	Where    []struct {
		Path  string `json:"path"`
		Count int64  `json:"count"`
	} `json:"where"`
	More int `json:"more"`
}

// kindNamed returns the document's facts of one kind.
func kindNamed(t *testing.T, doc document, kind string) kindDoc {
	t.Helper()
	for _, k := range doc.Inspect.Kinds {
		if k.Kind == kind {
			return k
		}
	}
	t.Fatalf("inspect holds no kind %q: %+v", kind, doc.Inspect.Kinds)
	return kindDoc{}
}

// pngOf is a w by h PNG.
func pngOf(t *testing.T, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// zipOf is a zip archive of the named entries.
func zipOf(t *testing.T, entries map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	for name, content := range entries {
		f, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// TestScenarioInspectStatesKindsAndNotes proves a run that finishes inside its
// deadline states phase 3's facts: each kind read from content, the header
// facts of images and zip archives, the words and links of notes, the Go
// files without a test, the exact duplicates, and the notes built from them.
func TestScenarioInspectStatesKindsAndNotes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	picture := pngOf(t, 3, 2)
	writeRaw(t, root, "photos/a.png", picture)
	writeRaw(t, root, "photos/copy.png", picture)
	writeRaw(t, root, "backup/photos.zip", zipOf(t, map[string]string{"one.txt": "12345", "two.txt": "123"}))
	writeRaw(t, root, "notes/todo.md", "# Todo\n- [ ] write tests\n- [x] done\n[gone](missing.md) and [plan](plan.md)\n```\n- [ ] [not a link](nowhere.md)\n```\n")
	writeRaw(t, root, "notes/plan.md", "plan words here\n")
	writeRaw(t, root, "README.md", "read [me](notes/plan.md)\n")
	writeRaw(t, root, "src/go.mod", "module example.com/src\n")
	writeRaw(t, root, "src/main.go", "package main\n\nfunc main() {}\n")
	writeRaw(t, root, "src/util.go", "package main\n\nfunc util() {}\n")
	writeRaw(t, root, "src/util_test.go", "package main\n")
	writeRaw(t, root, "cmd/tool/tool.go", "package main\n\nfunc tool() {}\n")
	outside := t.TempDir()
	writeRaw(t, outside, "secret.md", "outside\n")
	if err := os.Symlink(outside, filepath.Join(root, "notes", "out")); err != nil {
		t.Fatal(err)
	}
	writeRaw(t, root, "notes/far.md", "[through a symlink](out/secret.md) [plan](plan.md)\n")

	doc := decodeAgent(t, itest.Run(t, root, "-r", "0"))
	if doc.Inspect == nil {
		t.Fatal("a finished run states no inspect facts")
	}
	if a := doc.Accounting; a.Stopped != "none" || a.Inspected == nil || *a.Inspected != 12 || a.NotInspected == nil || *a.NotInspected != 0 {
		t.Fatalf("accounting = %+v, want every one of the 12 files inspected", a)
	}
	var files int
	for _, k := range doc.Inspect.Kinds {
		files += k.Files
	}
	if files != 12 || doc.Inspect.Unreadable+doc.Inspect.Vanished+doc.Inspect.SkippedDirs != 0 {
		t.Fatalf("inspect = %+v, want the 12 files split by kind and nothing missed", doc.Inspect)
	}

	image := kindNamed(t, doc, "image")
	if image.Files != 2 || image.Bytes != int64(2*len(picture)) || image.Facts == nil || image.Facts.Pixels == nil {
		t.Fatalf("image = %+v, want both PNGs with their pixels", image)
	}
	if px := image.Facts.Pixels; px.Decoded != 2 || *px.Min != (dimensionsDoc{3, 2}) || *px.Max != (dimensionsDoc{3, 2}) {
		t.Fatalf("pixels = %+v, want two decoded 3x2 images", px)
	}
	archive := kindNamed(t, doc, "archive")
	if z := archive.Facts.Zip; z == nil || z.Archives != 1 || *z.Entries != 2 || *z.UnpackedBytes != 8 {
		t.Fatalf("archive = %+v, want one zip of 2 entries and 8 unpacked bytes", archive)
	}
	code := kindNamed(t, doc, "code")
	if g := code.Facts.Go; code.Files != 4 || g == nil || *g != (goDoc{Modules: 1, Packages: 2, Untested: 1, Files: 3, Paired: 1}) {
		t.Fatalf("code = %+v, want 4 code files, 1 module, cmd/tool the untested package, util.go paired", code.Facts.Go)
	}
	text := kindNamed(t, doc, "text")
	md := text.Facts.Markdown
	if text.Files != 5 || md == nil || md.Files != 4 || md.Links != 5 || md.BrokenLinks != 1 || md.UncheckedLinks != 1 || md.OpenTasks != 1 {
		t.Fatalf("text = %+v, markdown = %+v; want 4 notes, 5 links, 1 broken, 1 unchecked through the symlink, 1 open task", text, md)
	}
	if md.Unlinked == nil || *md.Unlinked != 2 {
		t.Fatalf("unlinked = %v, want todo.md and far.md, since a README needs no link", md.Unlinked)
	}

	dup := doc.Inspect.Duplicates
	if dup.Files != 1 || dup.Bytes != int64(len(picture)) || !dup.Exact || len(dup.Groups) != 1 {
		t.Fatalf("duplicates = %+v, want the one copied PNG", dup)
	}
	if want := []string{"photos/a.png", "photos/copy.png"}; !reflect.DeepEqual(dup.Groups[0].Paths, want) {
		t.Fatalf("group = %v, want %v", dup.Groups[0].Paths, want)
	}
	var notes []string
	for _, n := range doc.Inspect.Notes {
		notes = append(notes, n.Kind+" "+strconv.FormatInt(n.Quantity, 10)+" "+n.Unit+" "+n.What+" @ "+n.Where[0].Path)
	}
	want := []string{
		"image " + strconv.Itoa(len(picture)) + " bytes duplicated in 1 file @ photos",
		"text 2 notes notes with no inbound link @ notes",
		"code 1 packages Go packages without a test @ cmd/tool",
		"text 1 links broken links @ notes",
		"text 1 tasks open tasks @ notes",
	}
	if !reflect.DeepEqual(notes, want) {
		t.Fatalf("notes =\n%q\nwant\n%q", notes, want)
	}
}

// TestScenarioInspectFollowsTheWalkFilters proves phase 3 reads exactly the
// files the walk counted: a hidden file only with --all, and never a file an
// exclude pattern left out.
func TestScenarioInspectFollowsTheWalkFilters(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, name := range []string{"a.txt", ".hidden.txt", "c.log"} {
		writeRaw(t, root, name, "same content\n")
	}
	for _, tt := range []struct {
		name   string
		args   []string
		files  int
		copies int
	}{
		{"hidden and excluded left out", []string{"--exclude", "*.log"}, 1, 0},
		{"hidden with --all", []string{"-a", "--exclude", "*.log"}, 2, 1},
		{"everything", []string{"-a"}, 3, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := decodeAgent(t, itest.Run(t, root, append([]string{"-r", "0"}, tt.args...)...))
			if doc.Accounting.Inspected == nil || *doc.Accounting.Inspected != tt.files {
				t.Fatalf("inspected = %v, want %d", doc.Accounting.Inspected, tt.files)
			}
			if doc.Inspect.Duplicates.Files != tt.copies {
				t.Fatalf("duplicates = %+v, want %d copies", doc.Inspect.Duplicates, tt.copies)
			}
		})
	}
}

// TestScenarioInspectNeverStartsAfterACutWalk proves a pass that never started
// adds nothing: the document then equals the view of the phases that ran.
func TestScenarioInspectNeverStartsAfterACutWalk(t *testing.T) {
	t.Parallel()
	doc := decodeAgent(t, itest.Run(t, fixture(t), "-r", "0", "-t", "1ns"))
	if doc.Accounting.Stopped != "walk" {
		t.Fatalf("accounting = %+v, want the walk cut", doc.Accounting)
	}
	if doc.Inspect != nil || doc.Accounting.Inspected != nil || doc.Accounting.NotInspected != nil {
		t.Fatalf("inspect = %+v, accounting = %+v; want no phase 3 facts", doc.Inspect, doc.Accounting)
	}
}

// TestScenarioInspectCutByTheDeadlineIsDeclared proves a deadline that cuts
// phase 3 after the walk and the count finished is a declared partial view:
// stopped names inspect and its limit, and the duplicates are not exact. The
// files are sparse PNGs of one size, which the count skips without opening and
// phase 3 must sum whole, far more than the limit allows.
func TestScenarioInspectCutByTheDeadlineIsDeclared(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for i := range 32 {
		path := filepath.Join(root, "p"+strconv.Itoa(i)+".png")
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, 63<<20); err != nil {
			t.Fatal(err)
		}
	}
	doc := decodeAgent(t, itest.Run(t, root, "-r", "0", "-m", "0", "-t", "250ms"))
	a := doc.Accounting
	if a.Stopped != "inspect" || a.Limit != "250ms" {
		t.Fatalf("accounting = %+v, want phase 3 cut by its 250ms deadline", a)
	}
	if a.Inspected == nil || a.NotInspected == nil || *a.Inspected+*a.NotInspected != 32 {
		t.Fatalf("accounting = %+v, want inspected and not inspected to cover the 32 files", a)
	}
	if doc.Inspect == nil || doc.Inspect.Duplicates.Exact {
		t.Fatalf("inspect = %+v, want duplicates declared inexact", doc.Inspect)
	}
	if !doc.Totals.BytesExact || !doc.Totals.LinesExact {
		t.Fatalf("totals = %+v, want the walk and the count exact", doc.Totals)
	}
}

// TestScenarioInspectCountsHardLinksOnce proves the links of one inode are one
// file: they never waste bytes, and only a second inode with equal content is a
// copy.
func TestScenarioInspectCountsHardLinksOnce(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRaw(t, root, "a.bin", "same content")
	writeRaw(t, root, "c.bin", "same content")
	writeRaw(t, root, "solo/x.bin", "only one inode")
	for from, to := range map[string]string{"a.bin": "b.bin", "solo/x.bin": "solo/y.bin"} {
		if err := os.Link(filepath.Join(root, from), filepath.Join(root, filepath.FromSlash(to))); err != nil {
			t.Fatal(err)
		}
	}
	dup := decodeAgent(t, itest.Run(t, root, "-r", "0")).Inspect.Duplicates
	if dup.Files != 1 || dup.Bytes != 12 || len(dup.Groups) != 1 || !dup.Exact {
		t.Fatalf("duplicates = %+v, want one 12-byte copy: c.bin of a.bin, whose link b.bin is the same file", dup)
	}
	if want := []string{"a.bin", "c.bin"}; !reflect.DeepEqual(dup.Groups[0].Paths, want) {
		t.Fatalf("group = %v, want %v", dup.Groups[0].Paths, want)
	}
}

// TestScenarioInspectStaysBounded proves the document is a bounded summary at
// any tree size: a tree with more groups, copies, extensions and locations
// than the bounds lists the largest of each, counts the rest, and keeps its
// totals exact.
func TestScenarioInspectStaysBounded(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for g := range 12 {
		for c := range 9 {
			writeRaw(t, root, "copies"+strconv.Itoa(c)+"/g"+strconv.Itoa(g)+".x"+strconv.Itoa(g), strings.Repeat("x", 10+g))
		}
	}
	for d := range 9 {
		writeRaw(t, root, "notes"+strconv.Itoa(d)+"/a.md", "[gone](gone"+strconv.Itoa(d)+".md)\n")
	}
	res := itest.Run(t, root, "-r", "0")
	doc := decodeAgent(t, res)
	if len(res.Stdout) > 8<<10 {
		t.Fatalf("the document is %d bytes, want a bounded summary under 8 KiB", len(res.Stdout))
	}
	dup := doc.Inspect.Duplicates
	if dup.Files != 12*8 || len(dup.Groups) != 8 || dup.GroupsMore != 4 || len(dup.Groups[0].Paths) != 6 || dup.Groups[0].More != 3 {
		t.Fatalf("duplicates = %d copies, %d groups and %d more; want 96, 8 and 4, each listing 6 paths and 3 more", dup.Files, len(dup.Groups), dup.GroupsMore)
	}
	if len(dup.Where) != 6 || dup.WhereMore != 2 {
		t.Fatalf("where = %d and %d more, want 6 and 2", len(dup.Where), dup.WhereMore)
	}
	text := kindNamed(t, doc, "text")
	if len(text.Extensions) != 6 || text.ExtensionsMore != 7 || text.Files != 12*9+9 {
		t.Fatalf("text = %d extensions and %d more over %d files, want 6, 7 and 117", len(text.Extensions), text.ExtensionsMore, text.Files)
	}
	for _, n := range doc.Inspect.Notes {
		if n.Unit == "links" && (n.Quantity != 9 || len(n.Where) != 6 || n.More != 3) {
			t.Fatalf("broken links = %+v, want 9 links in 6 locations and 3 more", n)
		}
	}
}

// TestScenarioInspectCountsWhatItCannotRead proves a file phase 3 is refused
// is a counted fact, not a failure: the run exits 0, and the claims that need
// the file are not exact.
func TestScenarioInspectCountsWhatItCannotRead(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRaw(t, root, "a.md", "same")
	writeRaw(t, root, "b.md", "same")
	locked := filepath.Join(root, "b.md")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o644) })
	doc := decodeAgent(t, itest.Run(t, root, "-r", "0"))
	in := doc.Inspect
	if in.Unreadable != 1 || *doc.Accounting.Inspected != 1 || *doc.Accounting.NotInspected != 1 {
		t.Fatalf("inspect = %+v, accounting = %+v; want b.md unreadable and a.md inspected", in, doc.Accounting)
	}
	if in.Duplicates.Exact || in.Duplicates.Unhashed != 1 || kindNamed(t, doc, "text").Facts.Markdown.Unlinked != nil {
		t.Fatalf("inspect = %+v, want inexact duplicates with b.md unhashed and unlinked unproven", in)
	}
}

// TestScenarioInspectStatesWhatItLeftUnhashed proves colliding files at or
// above the large-file cap are not summed under a deadline, and the document
// says how many, so no duplicate is a lower bound with its reason.
func TestScenarioInspectStatesWhatItLeftUnhashed(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, name := range []string{"a.iso", "b.iso"} {
		path := filepath.Join(root, name)
		writeRaw(t, root, name, "")
		if err := os.Truncate(path, 64<<20); err != nil {
			t.Fatal(err)
		}
	}
	dup := decodeAgent(t, itest.Run(t, root, "-r", "0")).Inspect.Duplicates
	if dup.Exact || dup.Unhashed != 2 || dup.Files != 0 {
		t.Fatalf("duplicates = %+v, want the two capped files unhashed and none claimed", dup)
	}
}
