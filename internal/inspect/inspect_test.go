package inspect_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

// tree writes each file of a slash-separated name to its content below a new
// root, and returns the root.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// walked is the pass's plan over the directories a walk with opts reads.
func walked(t *testing.T, root string, opts scan.WalkOptions) inspect.Plan {
	t.Helper()
	snap, err := scan.New().Walk(context.Background(), root, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	return inspect.Plan{Root: snap.Root, Dirs: snap.Dirs}
}

// afterTick waits until the filesystem's clock has passed every timestamp
// under root, so a change the test makes next moves its directory's witness:
// a change inside the same coarse tick is invisible to it
// (architecture/inspect.md).
func afterTick(t *testing.T, root string) {
	t.Helper()
	var stamp time.Time
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.ModTime().After(stamp) {
			stamp = info.ModTime()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(t.TempDir(), "probe")
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if err := os.WriteFile(probe, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(probe); err == nil && info.ModTime().After(stamp) {
			return
		}
	}
	t.Fatal("the filesystem clock did not move in 5s")
}

func run(t *testing.T, root string, opts inspect.Options) inspect.Result {
	t.Helper()
	return inspect.New().Inspect(context.Background(), walked(t, root, scan.WalkOptions{All: opts.All, Exclude: opts.Exclude}), opts)
}

func encoded(t *testing.T, encode func(*bytes.Buffer, image.Image) error, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func archived(t *testing.T, entries ...string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range entries {
		f, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err == nil {
			_, err = io.WriteString(f, name)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// sample is a tree with every kind, every note and one duplicate group.
func sample(t *testing.T) map[string]string {
	t.Helper()
	pngOf := func(b *bytes.Buffer, m image.Image) error { return png.Encode(b, m) }
	jpegOf := func(b *bytes.Buffer, m image.Image) error { return jpeg.Encode(b, m, nil) }
	gifOf := func(b *bytes.Buffer, m image.Image) error { return gif.Encode(b, m, nil) }
	return map[string]string{
		"img/big.png":       encoded(t, pngOf, 40, 30),
		"img/small.jpg":     encoded(t, jpegOf, 2, 5),
		"img/tall.gif":      encoded(t, gifOf, 1, 10),
		"img/broken.png":    "\x89PNG\r\n\x1a\nnot really",
		"img/copy/big.png":  encoded(t, pngOf, 40, 30),
		"img/pic.webp":      "RIFF\x00\x00\x00\x00WEBPVP8 ",
		"arc/a.zip":         archived(t, "one", "three"),
		"arc/bad.zip":       "PK\x03\x04 not a zip at all",
		"arc/b.tar.xz":      "\xfd7zXZ\x00\x00",
		"doc/p.pdf":         "%PDF-1.4\n",
		"media/v.mp4":       "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom",
		"media/s.mp3":       "ID3\x03\x00",
		"bin/blob":          "\x00\x01\x02",
		"src/go.mod":        "module x\n",
		"src/a.go":          "package a\n",
		"src/a_test.go":     "package a\n\n",
		"src/b.go":          "package a\n\n\n",
		"src/b_gen.go":      "package a // gen\n",
		"cmd/main.go":       "package main\n\nfunc main() {}\n",
		"notes/README.md":   "start [one](one.md) [lost](lost.md)\n",
		"notes/one.md":      "- [ ] first\n- [ ] second\n[two](sub/two.md)\n",
		"notes/sub/two.md":  "two words\n[back](../one.md) [gone](../gone.md)\n",
		"notes/sub/lone.md": "nobody links here\n",
		"notes/plain.txt":   "three plain words\n",
		"notes/empty.md":    "",
	}
}

// TestInspectStatesEveryKindsFacts proves each kind's files, extensions and
// facts, the duplicates, and the notes built from them.
func TestInspectStatesEveryKindsFacts(t *testing.T) {
	t.Parallel()
	files := sample(t)
	root := tree(t, files)
	result := run(t, root, inspect.Options{Workers: 3})
	if result.Stopped != scan.StopNone || result.Inspected != len(files) || result.Unreadable+result.Vanished+result.SkippedDirs != 0 {
		t.Fatalf("result = %+v; want all %d files inspected and nothing missed", result, len(files))
	}
	if len(result.Files) != len(files) || !slices.IsSortedFunc(result.Files, func(a, b inspect.File) int { return strings.Compare(a.Rel, b.Rel) }) {
		t.Fatalf("files = %d listed, want all %d by path", len(result.Files), len(files))
	}
	for _, f := range result.Files {
		if want := map[string]string{"src/a_test.go": "src/a.go"}[f.Rel]; f.Source != want || f.Size != int64(len(files[f.Rel])) || f.Role != role.Of(f.Rel) {
			t.Fatalf("file = %+v, want its size, role and the source it names (%q)", f, want)
		}
	}
	byKind := map[inspect.Kind]inspect.KindFacts{}
	for _, k := range result.Kinds {
		byKind[k.Kind] = k
	}
	want := map[inspect.Kind]int{
		inspect.Image: 6, inspect.Archive: 3, inspect.Document: 1, inspect.Video: 1,
		inspect.Audio: 1, inspect.Other: 1, inspect.Code: 5, inspect.Text: 7,
	}
	for kind, n := range want {
		if byKind[kind].Files != n {
			t.Errorf("%v files = %d, want %d", kind, byKind[kind].Files, n)
		}
	}
	if px := byKind[inspect.Image].Pixels; *px != (inspect.Pixels{Decoded: 4, Min: inspect.Dimensions{Width: 1, Height: 10}, Max: inspect.Dimensions{Width: 40, Height: 30}}) {
		t.Errorf("pixels = %+v, want 4 decoded from 1x10, narrower than 2x5 of as many pixels, to 40x30", *px)
	}
	if z := byKind[inspect.Archive].Zip; *z != (inspect.Zip{Archives: 1, Entries: 2, Unpacked: 8}) {
		t.Errorf("zip = %+v, want one archive of 2 entries and 8 bytes", *z)
	}
	if g := byKind[inspect.Code].Go; *g != (inspect.Go{Modules: 1, Packages: 2, Untested: 1, Files: 3, Paired: 1}) {
		t.Errorf("go = %+v, want 1 module, 2 packages with cmd untested, 3 source files, a.go paired", *g)
	}
	text := byKind[inspect.Text]
	if *text.Words != (inspect.Words{Files: 7, Words: 24}) {
		t.Errorf("words = %+v, want 24 words in 7 files", *text.Words)
	}
	if *text.Markdown != (inspect.Markdown{Files: 5, Links: 5, Broken: 2, Tasks: 2, Unlinked: 2}) {
		t.Errorf("markdown = %+v, want 5 notes, 5 links, 2 broken, 2 tasks, 2 unlinked", *text.Markdown)
	}
	if want := []inspect.Extension{{Ext: ".md", Files: 5}, {Ext: ".mod", Files: 1}, {Ext: ".txt", Files: 1}}; !reflect.DeepEqual(text.Extensions, want) {
		t.Errorf("text extensions = %+v, want %+v", text.Extensions, want)
	}
	size := int64(len(files["img/big.png"]))
	dup := result.Duplicates
	if dup.Files != 1 || dup.Bytes != size || !dup.Exact || len(dup.Groups) != 1 {
		t.Fatalf("duplicates = %+v, want the one copied PNG", dup)
	}
	if want := []string{"img/big.png", "img/copy/big.png"}; !reflect.DeepEqual(dup.Groups[0].Paths, want) || len(dup.Groups[0].Sum) != 64 {
		t.Fatalf("group = %+v, want %v and a sha256", dup.Groups[0], want)
	}
	if want := []inspect.Place{{Path: "img/copy", Files: 1, Bytes: size}}; !reflect.DeepEqual(dup.Where, want) {
		t.Fatalf("where = %+v, want %+v", dup.Where, want)
	}
	var notes []string
	for _, n := range result.Notes {
		notes = append(notes, n.Kind.String()+" "+n.Unit.String()+" "+n.What)
	}
	if want := []string{
		"image bytes duplicated in 1 file",
		"text links broken links",
		"text notes notes with no inbound link",
		"text tasks open tasks",
		"code packages Go packages without a test",
	}; !reflect.DeepEqual(notes, want) {
		t.Fatalf("notes =\n%q\nwant\n%q", notes, want)
	}
	consistent(t, result)
}

// TestInspectIsIndependentOfTheWorkerCount proves the facts of a finished pass
// do not depend on how many workers ran it.
func TestInspectIsIndependentOfTheWorkerCount(t *testing.T) {
	t.Parallel()
	root := tree(t, sample(t))
	one := run(t, root, inspect.Options{Workers: 1})
	eight := run(t, root, inspect.Options{Workers: 8})
	if !reflect.DeepEqual(one, eight) {
		t.Fatalf("Workers 1 =\n%+v\nWorkers 8 =\n%+v", one, eight)
	}
}

// TestInspectFollowsTheWalkFilters proves the pass lists exactly the files the
// walk counted: hidden files only with All, never an excluded file.
func TestInspectFollowsTheWalkFilters(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"a.txt": "same", ".h.txt": "same", "c.log": "same", ".dir/d.txt": "same"})
	exclude, err := scan.NewExclude([]string{"*.log"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		opts   inspect.Options
		files  int
		copies int
	}{
		{inspect.Options{}, 2, 1},
		{inspect.Options{Exclude: exclude}, 1, 0},
		{inspect.Options{All: true, Exclude: exclude}, 3, 2},
		{inspect.Options{All: true}, 4, 3},
	} {
		got := run(t, root, tt.opts)
		if got.Inspected != tt.files || got.Duplicates.Files != tt.copies {
			t.Errorf("All=%v exclude=%v: %d inspected, %d copies; want %d and %d",
				tt.opts.All, tt.opts.Exclude.Patterns(), got.Inspected, got.Duplicates.Files, tt.files, tt.copies)
		}
	}
}

// TestInspectLargeCapKeepsTheKindAndDropsTheWholeRead proves a file at or
// above Large is still sniffed, but is not read whole: its words, its links
// and its hash are not proven, so the counts that need them say so.
func TestInspectLargeCapKeepsTheKindAndDropsTheWholeRead(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"big.md":   "a long note that links [x](x.md)\n",
		"other.md": "a long note that links [y](y.md)\n",
		"small.md": "[big](big.md)\n",
	})
	got := run(t, root, inspect.Options{Large: 20})
	text := got.Kinds[0]
	if text.Kind != inspect.Text || text.Files != 3 || *text.Words != (inspect.Words{Files: 1, Words: 1}) {
		t.Fatalf("text = %+v, want 3 files and only small.md's word", text)
	}
	if text.Markdown.Unlinked != -1 || text.Markdown.Links != 1 {
		t.Fatalf("markdown = %+v, want unlinked unproven while a note is unread", *text.Markdown)
	}
	if got.Duplicates.Exact || got.Duplicates.Files != 0 || got.Duplicates.Unhashed != 2 {
		t.Fatalf("duplicates = %+v, want the two colliding notes left unhashed", got.Duplicates)
	}
}

// TestInspectMissesWhatItCannotRead proves a refused, vanished or changed file
// is not inspected and not an error, and leaves the counts that need it
// unproven.
func TestInspectMissesWhatItCannotRead(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"refused.md": "aaaa", "vanished.md": "bbbb", "changed.md": "cccc", "kept.md": "dddd",
	})
	open := func(path string) (*os.File, error) {
		switch filepath.Base(path) {
		case "refused.md":
			return nil, fs.ErrPermission
		case "vanished.md":
			return nil, fs.ErrNotExist
		case "changed.md":
			if err := os.WriteFile(path, []byte("grown content"), 0o644); err != nil {
				return nil, err
			}
		}
		return os.Open(path)
	}
	got := run(t, root, inspect.Options{Workers: 2, Open: open})
	if got.Inspected != 1 || got.Unreadable != 1 || got.Vanished != 2 || got.Stopped != scan.StopNone {
		t.Fatalf("result = %+v, want kept.md inspected, one unreadable, two vanished, no stop", got)
	}
	if got.Kinds[0].Markdown.Unlinked != -1 || got.Duplicates.Exact {
		t.Fatalf("result = %+v, want unlinked unproven and duplicates inexact", got)
	}
	consistent(t, got)
}

// TestInspectIOFailureIsAFact proves an open or read failure on a file never
// ends the pass: an EIO, as a failing disk returns, counts in IOErrors, any
// other failure in Unreadable, and the claims that need the file degrade: the
// duplicates are inexact and unlinked is unproven.
func TestInspectIOFailureIsAFact(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"a.md": "text", "b.md": "more"})
	for _, tt := range []struct {
		name               string
		open               func(string) (*os.File, error)
		unreadable, ioErrs int
	}{
		{"EIO at open", func(p string) (*os.File, error) { return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.EIO} }, 0, 2},
		{"a failed read", func(p string) (*os.File, error) { return os.OpenFile(p, os.O_WRONLY, 0) }, 2, 0},
	} {
		got := inspect.New().Inspect(context.Background(), walked(t, root, scan.WalkOptions{}), inspect.Options{Workers: 2, Open: tt.open})
		if got.Stopped != scan.StopNone || got.Inspected != 0 || got.Unreadable != tt.unreadable || got.IOErrors != tt.ioErrs || got.Duplicates.Unhashed != 2 || got.Duplicates.Exact {
			t.Errorf("%s: result = %+v, want %d unreadable, %d I/O errors, unhashed, and no stop", tt.name, got, tt.unreadable, tt.ioErrs)
		}
	}
}

// trigger is a context a test ends at a chosen moment, with a chosen cause:
// context.DeadlineExceeded for a spent deadline, context.Canceled for an
// interrupt.
type trigger struct {
	context.Context
	cause error
	once  sync.Once
	done  chan struct{}
}

func newTrigger(cause error) *trigger {
	return &trigger{Context: context.Background(), cause: cause, done: make(chan struct{})}
}

func (c *trigger) Done() <-chan struct{} { return c.done }

func (c *trigger) Err() error {
	select {
	case <-c.done:
		return c.cause
	default:
		return nil
	}
}

func (c *trigger) fire() { c.once.Do(func() { close(c.done) }) }

// spendAfter spends the deadline at the n-th observation and checks that
// every observation is a correct partial view whose counters never fall.
type spendAfter struct {
	t     *testing.T
	ctx   *trigger
	n     int
	seen  int
	last  inspect.Progress
	extra []inspect.Result
}

func (s *spendAfter) Publish(p inspect.Progress) {
	s.seen++
	if p.Files < s.last.Files || p.Bytes < s.last.Bytes || p.Hashed < s.last.Hashed {
		s.t.Errorf("observation %d falls: %+v after %+v", s.seen, p, s.last)
	}
	s.last = p
	facts := p.Facts()
	if facts.Stopped == scan.StopNone || int64(facts.Inspected) != p.Files {
		s.t.Errorf("observation %d: facts = %d inspected, stopped %v; want the counters, declared cut", s.seen, facts.Inspected, facts.Stopped)
	}
	s.extra = append(s.extra, facts)
	if s.seen >= s.n {
		s.ctx.fire()
	}
}

// ticking is a clock that moves a second per reading, so every fold publishes.
func ticking() func() time.Time {
	var mu sync.Mutex
	now := time.Unix(0, 0)
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(time.Second)
		return now
	}
}

// TestInspectCutAtAnyFoldIsConsistent proves the pass can end at any instant,
// by a deadline or an interrupt: whatever it folded before is a whole,
// self-consistent result that names the cause, and every live observation is
// one too.
func TestInspectCutAtAnyFoldIsConsistent(t *testing.T) {
	t.Parallel()
	files := sample(t)
	root := tree(t, files)
	plan := walked(t, root, scan.WalkOptions{})
	full := run(t, root, inspect.Options{Workers: 4})
	cuts := 0
	for n := range 2 * (len(files) + 4) {
		cause, stop := error(context.DeadlineExceeded), scan.StopDeadline
		if n%2 == 1 {
			cause, stop = context.Canceled, scan.StopInterrupt
		}
		ctx := newTrigger(cause)
		sink := &spendAfter{t: t, ctx: ctx, n: n / 2}
		if n/2 == 0 {
			ctx.fire()
		}
		got := inspect.New().Inspect(ctx, plan, inspect.Options{Workers: 4, Sink: sink, Now: ticking()})
		if got.Stopped != scan.StopNone && got.Stopped != stop {
			t.Fatalf("cut after %d by %v: stopped %v, want %v", n/2, cause, got.Stopped, stop)
		}
		if got.Stopped != scan.StopNone {
			cuts++
		}
		consistent(t, got)
		for _, facts := range sink.extra {
			consistent(t, facts)
		}
		switch {
		case got.Stopped == scan.StopNone && !reflect.DeepEqual(got, full):
			t.Fatalf("cut after %d finished with other facts:\n%+v\nwant\n%+v", n, got, full)
		case got.Stopped != scan.StopNone && got.Inspected > full.Inspected:
			t.Fatalf("cut after %d inspected %d of %d", n, got.Inspected, full.Inspected)
		case got.Stopped != scan.StopNone && got.Duplicates.Exact:
			t.Fatalf("cut after %d: duplicates claim to be exact", n)
		}
		if got.Stopped != scan.StopNone {
			for _, k := range got.Kinds {
				if k.Markdown != nil && k.Markdown.Unlinked != -1 {
					t.Fatalf("cut after %d states %d unlinked notes", n, k.Markdown.Unlinked)
				}
			}
		}
	}
	if cuts < len(files) {
		t.Fatalf("%d of %d runs were cut, want most of them, so the cut is what this proves", cuts, 2*(len(files)+4))
	}
}

// consistent checks that a result's totals are the sums of its parts, and that
// a bounded list sums to its total exactly when it says nothing more remains.
func consistent(t *testing.T, r inspect.Result) {
	t.Helper()
	var files int
	var size int64
	for _, k := range r.Kinds {
		files += k.Files
		size += k.Bytes
		var exts int
		for _, e := range k.Extensions {
			exts += e.Files
		}
		if (k.ExtensionsMore == 0) != (exts == k.Files) || exts > k.Files || len(k.Extensions) > inspect.KindExtensions {
			t.Errorf("%v: %d extensions and %d more hold %d files, want %d", k.Kind, len(k.Extensions), k.ExtensionsMore, exts, k.Files)
		}
	}
	if files != r.Inspected || size != r.Bytes {
		t.Errorf("kinds hold %d files and %d bytes, want %d and %d", files, size, r.Inspected, r.Bytes)
	}
	for _, n := range r.Notes {
		var sum int64
		for _, l := range n.Where {
			sum += l.Count
		}
		if (n.More == 0) != (sum == n.Quantity) || sum > n.Quantity || len(n.Where) > inspect.NoteLocations {
			t.Errorf("note %q: %d locations and %d more sum to %d, want %d", n.What, len(n.Where), n.More, sum, n.Quantity)
		}
	}
	d := r.Duplicates
	var copies, wasted, whereFiles, whereBytes int64
	whole := d.GroupsMore == 0
	for _, g := range d.Groups {
		copies += int64(len(g.Paths) + g.More - 1)
		wasted += g.Size * int64(len(g.Paths)+g.More-1)
		if len(g.Paths) > inspect.GroupPaths {
			t.Errorf("group of %d paths, want at most %d", len(g.Paths), inspect.GroupPaths)
		}
	}
	for _, p := range d.Where {
		whereFiles += int64(p.Files)
		whereBytes += p.Bytes
	}
	if whole != (copies == int64(d.Files) && wasted == d.Bytes) || copies > int64(d.Files) || len(d.Groups) > inspect.DuplicateGroups {
		t.Errorf("duplicates = %+v, want groups that sum to its counts unless more remain", d)
	}
	if (d.WhereMore == 0) != (whereFiles == int64(d.Files) && whereBytes == d.Bytes) || len(d.Where) > inspect.DuplicatePlaces {
		t.Errorf("duplicates = %+v, want places that sum to its counts unless more remain", d)
	}
}

// TestInspectInterruptIsACut proves an interrupt ends the pass like a spent
// deadline: the facts folded so far, declared cut by an interrupt, no error.
func TestInspectInterruptIsACut(t *testing.T) {
	t.Parallel()
	root := tree(t, sample(t))
	plan := walked(t, root, scan.WalkOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := inspect.New().Inspect(ctx, plan, inspect.Options{Workers: 2})
	if got.Stopped != scan.StopInterrupt || got.Inspected != 0 || got.Duplicates.Exact {
		t.Fatalf("Inspect = %+v; want nothing folded and the interrupt named", got)
	}
	consistent(t, got)
}

// TestInspectJoinsItsGoroutines proves every goroutine the pass starts has
// exited when it returns: finished, cut by a deadline, and interrupted
// mid-read.
func TestInspectJoinsItsGoroutines(t *testing.T) {
	baseline := runtime.NumGoroutine()
	root := t.TempDir()
	for _, name := range []string{"a.bin", "b.bin"} {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, 256<<20); err != nil {
			t.Fatal(err)
		}
	}
	plan := walked(t, root, scan.WalkOptions{})
	small := tree(t, map[string]string{"a.md": "a", "b/c.md": "c"})
	if got := inspect.New().Inspect(context.Background(), walked(t, small, scan.WalkOptions{}), inspect.Options{Workers: 4}); got.Inspected != 2 {
		t.Fatalf("Inspect = %+v, want both files", got)
	}
	waitForGoroutines(t, baseline)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if got := inspect.New().Inspect(ctx, plan, inspect.Options{Workers: 4}); got.Stopped != scan.StopDeadline {
		t.Fatalf("Inspect = %+v; want a cut pass", got)
	}
	waitForGoroutines(t, baseline)

	ctx, cancel = context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if got := inspect.New().Inspect(ctx, plan, inspect.Options{Workers: 4}); got.Stopped != scan.StopInterrupt {
		t.Fatalf("Inspect = %+v; want a pass cut by the interrupt", got)
	}
	waitForGoroutines(t, baseline)
}

func waitForGoroutines(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("goroutines = %d, want at most the baseline %d", runtime.NumGoroutine(), baseline)
}

// TestInspectDuplicatesAcrossKinds proves groups go by wasted bytes, a note
// whose copies span kinds is tagged all, and a directory that changed or
// vanished since the walk is skipped rather than failed, which leaves the
// duplicates inexact.
func TestInspectDuplicatesAcrossKinds(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"a.txt": "twelve bytes", "b/a.txt": "twelve bytes", "c/a.txt": "twelve bytes",
		"x.bin":        "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f\x10\x11\x12\x13",
		"d/x.bin":      "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f\x10\x11\x12\x13",
		"e/gone/z.txt": "z",
	})
	plan := walked(t, root, scan.WalkOptions{})
	if err := os.RemoveAll(filepath.Join(root, "e", "gone")); err != nil {
		t.Fatal(err)
	}
	got := inspect.New().Inspect(context.Background(), plan, inspect.Options{Workers: 2})
	dup := got.Duplicates
	if dup.Files != 3 || dup.Bytes != 44 || len(dup.Groups) != 2 || dup.Groups[0].Size != 12 || dup.Groups[1].Size != 20 {
		t.Fatalf("duplicates = %+v, want the 24 wasted text bytes before the 20 binary ones", dup)
	}
	// d/x.bin sorts first, so it is the original and the root holds the copy.
	if want := []inspect.Place{{Path: ".", Files: 1, Bytes: 20}, {Path: "b", Files: 1, Bytes: 12}, {Path: "c", Files: 1, Bytes: 12}}; !reflect.DeepEqual(dup.Where, want) {
		t.Fatalf("where = %+v, want %+v", dup.Where, want)
	}
	if len(got.Notes) != 1 || got.Notes[0].Kind != inspect.All || got.Notes[0].Quantity != 44 {
		t.Fatalf("notes = %+v, want one duplicates note tagged all", got.Notes)
	}
	if got.Inspected != 5 || got.SkippedDirs != 2 || dup.Exact {
		t.Fatalf("result = %+v, want the five files that remain, e and e/gone skipped, inexact duplicates", got)
	}
	consistent(t, got)
}

// TestInspectHardLinksAreOneFile proves the links of one inode are one file:
// they never waste bytes, and only a second inode with equal content is a
// copy.
func TestInspectHardLinksAreOneFile(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"a.bin": "same content", "c.bin": "same content", "solo/x.bin": "only one inode"})
	for from, to := range map[string]string{"a.bin": "b.bin", "solo/x.bin": "solo/y.bin"} {
		if err := os.Link(filepath.Join(root, from), filepath.Join(root, filepath.FromSlash(to))); err != nil {
			t.Fatal(err)
		}
	}
	got := run(t, root, inspect.Options{Workers: 2})
	dup := got.Duplicates
	if got.Inspected != 5 || dup.Files != 1 || dup.Bytes != 12 || len(dup.Groups) != 1 || !dup.Exact {
		t.Fatalf("result = %+v, want one copy of 12 bytes from five inspected links", got)
	}
	if want := []string{"a.bin", "c.bin"}; !reflect.DeepEqual(dup.Groups[0].Paths, want) {
		t.Fatalf("group = %v, want %v: b.bin is a.bin", dup.Groups[0].Paths, want)
	}
}

// TestInspectStaysInsideTheRoot proves a directory swapped for a symlink or a
// file since the walk is skipped: nothing outside the root is read, and the
// pass does not fail.
func TestInspectStaysInsideTheRoot(t *testing.T) {
	t.Parallel()
	outside := tree(t, map[string]string{"secret.md": "outside words here [x](nope.md)\n", "key.txt": "k\n"})
	for _, swap := range []func(string) error{
		func(sub string) error { return os.Symlink(outside, sub) },
		func(sub string) error { return os.WriteFile(sub, []byte("now a file"), 0o644) },
	} {
		root := tree(t, map[string]string{"sub/deep/a.txt": "inside\n", "b.txt": "x"})
		plan := walked(t, root, scan.WalkOptions{})
		afterTick(t, root)
		sub := filepath.Join(root, "sub")
		if err := os.RemoveAll(sub); err != nil {
			t.Fatal(err)
		}
		if err := swap(sub); err != nil {
			t.Fatal(err)
		}
		got := inspect.New().Inspect(context.Background(), plan, inspect.Options{Workers: 2})
		// The root changed too, so it is skipped with sub and sub/deep.
		if got.Inspected != 0 || got.SkippedDirs != 3 || len(got.Kinds) != 0 || got.Stopped != scan.StopNone {
			t.Fatalf("result = %+v, want every changed directory skipped and nothing read", got)
		}
	}
}

// TestInspectOnlyReadsWhatTheWalkCounted proves a directory whose entries
// changed since the walk is skipped whole, so a file created after the walk is
// never inspected.
func TestInspectOnlyReadsWhatTheWalkCounted(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"kept/a.txt": "one\n", "late/b.txt": "two\n"})
	plan := walked(t, root, scan.WalkOptions{})
	afterTick(t, root)
	if err := os.WriteFile(filepath.Join(root, "late", "new.txt"), []byte("two words\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := inspect.New().Inspect(context.Background(), plan, inspect.Options{Workers: 2})
	if got.Inspected != 1 || got.SkippedDirs != 1 || got.Duplicates.Exact {
		t.Fatalf("result = %+v, want kept/a.txt alone, late skipped, inexact duplicates", got)
	}
}

// TestInspectNeverWaitsOnAFIFO proves a file swapped for a FIFO after the
// listing is vanished at once: the default opener never blocks in open(2).
func TestInspectNeverWaitsOnAFIFO(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n"})
	plan := walked(t, root, scan.WalkOptions{})
	open := func(p string) (*os.File, error) {
		if filepath.Base(p) == "a.txt" {
			if err := os.Remove(p); err != nil {
				return nil, err
			}
			if err := syscall.Mkfifo(p, 0o644); err != nil {
				return nil, err
			}
		}
		return scan.OpenRegular(p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got := inspect.New().Inspect(ctx, plan, inspect.Options{Workers: 1, Open: open})
	if got.Stopped != scan.StopNone || got.Vanished != 1 || got.Inspected != 1 {
		t.Fatalf("result = %+v, want the FIFO vanished and b.txt inspected without a stop", got)
	}
}

// TestInspectBoundsItsLists proves every list of a result keeps its bound and
// counts the rest, while the totals stay exact.
func TestInspectBoundsItsLists(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	for g := range inspect.DuplicateGroups + 3 {
		for c := range inspect.GroupPaths + 2 {
			files[fmt.Sprintf("d%02d/g%02d.x%d", c, g, g)] = strings.Repeat("x", 10+g)
		}
	}
	for d := range inspect.NoteLocations + 2 {
		files[fmt.Sprintf("notes%d/a.md", d)] = fmt.Sprintf("[gone](gone%d.md)\n", d)
	}
	got := run(t, tree(t, files), inspect.Options{Workers: 4})
	dup := got.Duplicates
	groups, copies := inspect.DuplicateGroups+3, inspect.GroupPaths+1
	if dup.Files != groups*copies || len(dup.Groups) != inspect.DuplicateGroups || dup.GroupsMore != 3 {
		t.Fatalf("duplicates = %d copies in %d groups and %d more, want %d copies and the bound", dup.Files, len(dup.Groups), dup.GroupsMore, groups*copies)
	}
	if g := dup.Groups[0]; len(g.Paths) != inspect.GroupPaths || g.More != 2 || g.Size != int64(10+groups-1) {
		t.Fatalf("largest group = %+v, want the largest size with %d paths and 2 more", g, inspect.GroupPaths)
	}
	if len(dup.Where) != inspect.DuplicatePlaces || dup.WhereMore != copies-inspect.DuplicatePlaces {
		t.Fatalf("where = %d and %d more, want the bound", len(dup.Where), dup.WhereMore)
	}
	if k := got.Kinds[0]; k.Kind != inspect.Text || len(k.Extensions) != inspect.KindExtensions || k.ExtensionsMore != groups+1-inspect.KindExtensions {
		t.Fatalf("text = %+v, want %d of the %d extensions and the rest counted", k, inspect.KindExtensions, groups+1)
	}
	for _, n := range got.Notes {
		if n.Unit == inspect.UnitLinks && (n.Quantity != int64(inspect.NoteLocations+2) || len(n.Where) != inspect.NoteLocations || n.More != 2) {
			t.Fatalf("broken links = %+v, want every link counted and the locations bounded", n)
		}
	}
	consistent(t, got)
}

// TestInspectSkipsARootThatIsGone proves a root that cannot be opened skips
// every directory and reads nothing, without a failure.
func TestInspectSkipsARootThatIsGone(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"a/b.md": "[x](y.md)\n", "c.txt": "c"})
	plan := walked(t, root, scan.WalkOptions{})
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	got := inspect.New().Inspect(context.Background(), plan, inspect.Options{Workers: 2})
	if got.SkippedDirs != len(plan.Dirs) || got.Inspected != 0 || got.Duplicates.Exact || got.Stopped != scan.StopNone {
		t.Fatalf("result = %+v, want all %d directories skipped", got, len(plan.Dirs))
	}
}
