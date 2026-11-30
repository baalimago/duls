package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/baalimago/duls/internal/activity"
	"github.com/baalimago/duls/internal/cache"
	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/plan"
	"github.com/baalimago/duls/internal/scan"
	"github.com/baalimago/duls/internal/tui"
)

var escape = regexp.MustCompile("\x1b\\[[0-9;]*m")

// visualForm forces the visual answer, so a test reads the layout a terminal
// would get without owning a terminal.
func visualForm(io.Writer) tui.Form { return tui.Visual }

// body is the size view of a visual answer as its layout text: the phase line,
// the strip and the blank line after it dropped, phase 3's sections after the
// next blank line dropped, every escape sequence removed, and every row box
// turned back into its two-column margin.
func body(out *bytes.Buffer) []string {
	all := strings.Split(strings.TrimSuffix(escape.ReplaceAllString(answer(out), ""), "\n"), "\n")
	var lines []string
	for _, line := range all[1:] {
		switch {
		case strings.HasPrefix(line, "\u2588"), line == "" && len(lines) == 0:
			continue
		case line == "":
			return lines
		}
		lines = append(lines, strings.Replace(line, "  \u25a0 ", "  ", 1))
	}
	return lines
}

// answer is the answer a visual run wrote last: everything after the frame's
// final erase, or the whole stream when no frame was drawn.
func answer(out *bytes.Buffer) string {
	raw := out.String()
	if cut := strings.LastIndex(raw, eraseEnd); cut >= 0 {
		return raw[cut+len(eraseEnd):]
	}
	return raw
}

// eraseEnd closes the frame's final erase (architecture/frame.md).
const eraseEnd = "\x1b[2K\x1b[J"

func writeFile(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "README.md", strings.Repeat("line\n", 20))
	writeFile(t, root, "meetings/a.md", strings.Repeat("line\n", 10))
	writeFile(t, root, "meetings/b.md", strings.Repeat("line\n", 10))
	writeFile(t, root, "meetings/c.md", strings.Repeat("line\n", 10))
	writeFile(t, root, "people/ana.md", strings.Repeat("line\n", 17))
	writeFile(t, root, "people/ben.md", strings.Repeat("line\n", 17))
	return root
}

func TestRunRendersTheDirectory(t *testing.T) {
	t.Parallel()
	root := fixture(t)
	var out bytes.Buffer
	if err := Run(context.Background(), Options{Stdout: &out, Cwd: root, Form: visualForm}, Request{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	view := strings.Join(body(&out), "\n")
	if !strings.HasPrefix(view, "  6 files · 420 B · 84 lines\n") {
		t.Fatalf("view = %q, want the bytes-first totals", view)
	}
	people := strings.Index(view, "people")
	meetings := strings.Index(view, "meetings")
	readme := strings.Index(view, "README.md")
	if !(people < meetings && meetings < readme) {
		t.Fatalf("rows are not ordered by bytes: %q", view)
	}
	if !strings.Contains(view, "84 lines") || strings.Contains(view, "partial") {
		t.Fatalf("view = %q, want a complete view", view)
	}
}

func TestRunEmptyDirectory(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := Run(context.Background(), Options{Stdout: &out, Cwd: t.TempDir(), Form: visualForm}, Request{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := body(&out)[0]; !strings.HasPrefix(got, "  0 files · 0 B · 0 lines") {
		t.Fatalf("view = %q, want the empty totals", got)
	}
}

// TestRunStyledEmptyViewStartsAtTheTotalsLine proves an empty view draws no
// strip: the phase line, then the totals line and the header, then phase 3.
func TestRunStyledEmptyViewStartsAtTheTotalsLine(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	opts := Options{
		Stdout: &out,
		Cwd:    t.TempDir(),
		Style:  func() tui.Style { return tui.New(tui.TrueColor) },
		Form:   visualForm,
		Width:  func(io.Writer) int { return 100 },
	}
	if err := Run(context.Background(), opts, Request{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(escape.ReplaceAllString(answer(&out), ""), "\n"), "\n")
	want := []string{"  0 files · 0 B · 0 lines", "  entry   files   size  share largest inside, without a row of its own", "", "  inspected 0 of 0"}
	if len(lines) != 5 || !strings.Contains(lines[0], "✓ walk") || !reflect.DeepEqual(lines[1:], want) {
		t.Fatalf("an empty styled view = %q, want the phase line, then %q", lines, want)
	}
}

func TestRunAllIncludesHiddenEntries(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "a.md", "a\n")
	writeFile(t, root, ".hidden.md", "b\n")
	var out bytes.Buffer
	if err := Run(context.Background(), Options{Stdout: &out, Cwd: root, Form: visualForm}, Request{All: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := body(&out)[0]; !strings.HasPrefix(got, "  2 files · 4 B · 2 lines") {
		t.Fatalf("view = %q, want both files", got)
	}
}

func TestRunOnAStreamWithoutATerminalWritesTheAgentDocument(t *testing.T) {
	t.Parallel()
	root := fixture(t)
	var out bytes.Buffer
	if err := Run(context.Background(), Options{Stdout: &out, Cwd: root}, Request{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	doc := out.String()
	if !json.Valid([]byte(doc)) {
		t.Fatalf("the agent answer is not JSON: %q", doc)
	}
	for _, want := range []string{
		`"root":"`, `"totals":{"files":6,"bytes":420,"lines":84`, `"entries":[`, `"accounting":{"stopped":"none"`,
		`"kinds":[{"kind":"text","files":6,"bytes":420,"share":100`, `"inspected":6,"notInspected":0}`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("document = %s, want it to hold %s", doc, want)
		}
	}
	if strings.Contains(doc, "\x1b") {
		t.Fatalf("the agent answer carries an escape sequence: %q", doc)
	}
}

// TestRunAddsNoPhaseFourAfterACut proves a pass that never started adds
// nothing: a cut walk or count leaves the document without phase 3's keys, and
// the visual form never runs it in this slice (architecture/inspect.md).
func TestRunAddsNoPhaseFourAfterACut(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := Run(context.Background(), Options{Stdout: &out, Cwd: fixture(t)}, Request{Timeout: time.Nanosecond}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if doc := out.String(); strings.Contains(doc, `"inspect"`) || strings.Contains(doc, `"inspected"`) || !strings.Contains(doc, `"stopped":"walk"`) {
		t.Fatalf("document = %s, want a cut walk and no phase 3", doc)
	}
}

func TestRunJSONWinsOverAVisualStream(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	opts := Options{Stdout: &out, Cwd: fixture(t), Form: visualForm}
	if err := Run(context.Background(), opts, Request{JSON: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !json.Valid(out.Bytes()) || strings.Contains(out.String(), "\x1b") {
		t.Fatalf("duls -json on a terminal = %q, want the agent document", out.String())
	}
}

func TestRunStyledAdaptsToTheWidthSeam(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for i := range 20 {
		writeFile(t, root, "team-"+string(rune('a'+i))+"/note.md", "line\n")
	}
	var out bytes.Buffer
	opts := Options{
		Stdout: &out,
		Cwd:    root,
		Style:  func() tui.Style { return tui.New(tui.TrueColor) },
		Form:   visualForm,
		Width:  func(io.Writer) int { return 60 },
	}
	if err := Run(context.Background(), opts, Request{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out.String(), "\x1b[38;2;") || !strings.Contains(out.String(), "█") {
		t.Fatalf("styled view carries no colour or strip: %q", out.String())
	}
	lines := strings.Split(strings.TrimSuffix(escape.ReplaceAllString(answer(&out), ""), "\n"), "\n")
	if got := utf8.RuneCountInString(lines[1]); got != 60 {
		t.Fatalf("strip is %d columns, want the 60 of a 60-column view", got)
	}
	for _, line := range lines {
		if got := utf8.RuneCountInString(line); got > 60 {
			t.Fatalf("line is %d columns, want at most 60: %q", got, line)
		}
	}
}

func TestRunFrameStartsAtOnce(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for i := range 20 {
		writeFile(t, root, "team-"+string(rune('a'+i))+"/note.md", "line\n")
	}
	var out bytes.Buffer
	opts := Options{
		Stdout: &out,
		Cwd:    root,
		Style:  func() tui.Style { return tui.New(tui.TrueColor) },
		Form:   visualForm,
		Width:  func(io.Writer) int { return 100 },
	}
	if err := Run(context.Background(), opts, Request{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	raw := out.String()
	cut := strings.LastIndex(raw, eraseEnd)
	if cut < 0 {
		t.Fatalf("the run drew no frame before its answer: %q", raw)
	}
	if frame := escape.ReplaceAllString(raw[:cut], ""); !strings.Contains(frame, "~") {
		t.Fatalf("the frame stated no lower bound: %q", frame)
	}
	last := answer(&out)
	if strings.Contains(last, "~") || strings.Contains(last, "partial") {
		t.Fatalf("the complete answer carries a mark or a footer: %q", last)
	}
}

func TestRunRejectsAMissingDirectory(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	err := Run(context.Background(), Options{Stdout: &out, Cwd: t.TempDir()}, Request{Path: "gone"})
	if err == nil || !strings.Contains(err.Error(), "inspect") {
		t.Fatalf("error = %v, want an inspect failure", err)
	}
}

func TestRunResolvesASymlinkedRoot(t *testing.T) {
	t.Parallel()
	real := t.TempDir()
	writeFile(t, real, "a.md", "a\n")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symbolic links are not available: %v", err)
	}
	var out bytes.Buffer
	if err := Run(context.Background(), Options{Stdout: &out, Cwd: link, Form: visualForm}, Request{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := body(&out)[0]; !strings.HasPrefix(got, "  1 file · 2 B · 1 line") {
		t.Fatalf("view = %q, want the linked directory's file", got)
	}
}

func TestRunRejectsAFile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "a.md", "a\n")
	err := Run(context.Background(), Options{Stdout: &bytes.Buffer{}, Cwd: root}, Request{Path: "a.md"})
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("error = %v, want a not-a-directory failure", err)
	}
}

// TestRunRendersWhatItHoldsOnAnInterrupt proves an interrupt is a cut like a
// spent deadline: the view of what is held, declared partial, and no error.
func TestRunRendersWhatItHoldsOnAnInterrupt(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var visual, agent bytes.Buffer
	if err := Run(ctx, Options{Stdout: &visual, Cwd: fixture(t), Form: visualForm}, Request{Timeout: time.Minute}); err != nil {
		t.Fatalf("an interrupt is an error: %v", err)
	}
	if lines := body(&visual); !strings.Contains(lines[len(lines)-1], "partial: walk interrupt") {
		t.Fatalf("view = %q, want the interrupt named in the footer", lines)
	}
	if err := Run(ctx, Options{Stdout: &agent, Cwd: fixture(t)}, Request{Timeout: time.Minute}); err != nil {
		t.Fatalf("an interrupt is an error: %v", err)
	}
	if doc := agent.String(); !strings.Contains(doc, `"stopped":"walk","cause":"interrupt","measured"`) || strings.Contains(doc, `"inspect"`) {
		t.Fatalf("document = %s, want the interrupted walk, no limit and no phase 3", doc)
	}
}

// failingWriter refuses every write, so the run reports one write error.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("boom") }

func TestRunReportsAWriteFailure(t *testing.T) {
	t.Parallel()
	err := Run(context.Background(), Options{Stdout: failingWriter{}, Cwd: fixture(t)}, Request{})
	if err == nil || !strings.Contains(err.Error(), "write: boom") {
		t.Fatalf("error = %v, want the write failure", err)
	}
}

func TestResolveRoot(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	notes := filepath.Join(work, "notes")
	if err := os.MkdirAll(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		cwd  string
		path string
		want string
	}{
		{"the empty path is the working directory", work, "", work},
		{"a relative path joins the working directory", work, "notes", notes},
		{"an absolute path is cleaned", work, filepath.Join(work, "notes", "..", "notes"), notes},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := resolveRoot(Options{Cwd: tt.cwd}, tt.path)
			if err != nil {
				t.Fatalf("resolveRoot: %v", err)
			}
			if got != tt.want {
				t.Fatalf("resolveRoot(%q, %q) = %q, want %q", tt.cwd, tt.path, got, tt.want)
			}
		})
	}
}

// TestContentStatesAPassCutBeforeItStarted proves a context that ended after
// the count and before phase 3 still gets phase 3's word: the pass says it was
// cut, by what, and that it inspected none of the walk's files
// (architecture/inspect.md).
func TestContentStatesAPassCutBeforeItStarted(t *testing.T) {
	t.Parallel()
	root := fixture(t)
	snapshot, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	planned := plan.New().Plan(snapshot, plan.Measured{Measured: snapshot.Files})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	facts := content(ctx, snapshot, planned, inspect.Options{Workers: 2}, activity.Options{})
	store, err := cache.Open(cache.Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := writeAgent(&out, store, root, 0, planned, facts); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"stopped":"inspect","cause":"interrupt","measured":6`, `"inspected":0,"notInspected":6}`} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("document = %s, want it to hold %s", out.String(), want)
		}
	}
}

// TestRunAfterACutWalkSkipsTheCount proves a walk cut by the deadline leaves
// the count unstarted: the answer's phase line marks it skipped, as the
// footer names the walk as the phase that stopped.
func TestRunAfterACutWalkSkipsTheCount(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "a/note.md", "line\n")
	var out bytes.Buffer
	opts := Options{Stdout: &out, Cwd: root, Form: visualForm, Width: func(io.Writer) int { return 150 }}
	if err := Run(context.Background(), opts, Request{Timeout: time.Nanosecond}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	lines := strings.Split(escape.ReplaceAllString(answer(&out), ""), "\n")
	if !strings.Contains(lines[0], "– count") || strings.Contains(lines[0], "◐ count") || !strings.Contains(out.String(), "partial: walk") {
		t.Fatalf("answer = %q, want the count skipped after a cut walk", lines)
	}
}

// TestRunAnswerFitsTheWidthAtPrintTime proves the answer is laid out for the
// terminal's width when it prints, not when the run began.
func TestRunAnswerFitsTheWidthAtPrintTime(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "a/note.md", "line\n")
	var calls atomic.Int32
	width := func(io.Writer) int {
		if calls.Add(1) == 1 {
			return 150
		}
		return 60
	}
	var out bytes.Buffer
	opts := Options{Stdout: &out, Cwd: root, Form: visualForm, Width: width, Style: func() tui.Style { return tui.New(tui.TrueColor) }}
	if err := Run(context.Background(), opts, Request{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	lines := strings.Split(escape.ReplaceAllString(answer(&out), ""), "\n")
	if got := utf8.RuneCountInString(lines[1]); got != 60 {
		t.Fatalf("strip = %d columns, want the 60 the terminal had at print time", got)
	}
}

// TestRunSkipsAnIOErrorBelowTheRoot proves a failing disk's EIO below the root
// ends no run: the answer prints, the file is skipped, the totals and its
// directory's row are lower bounds, and the footer and the document count the
// I/O error apart from the permission refusals.
func TestRunSkipsAnIOErrorBelowTheRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "disk/ok.md", "one\n")
	writeFile(t, root, "disk/bad.md", "two\n")
	writeFile(t, root, "fine/c.md", "three\n")
	bad := filepath.Join(root, "disk", "bad.md")
	lstat := func(p string) (fs.FileInfo, error) {
		if p == bad {
			return nil, &fs.PathError{Op: "lstat", Path: p, Err: syscall.EIO}
		}
		return os.Lstat(p)
	}
	var out bytes.Buffer
	opts := Options{Stdout: &out, Cwd: root, Form: visualForm, Width: func(io.Writer) int { return 150 }, Lstat: lstat}
	if err := Run(context.Background(), opts, Request{}); err != nil {
		t.Fatalf("Run: %v, want the I/O error skipped", err)
	}
	visual := escape.ReplaceAllString(answer(&out), "")
	// Only the walk's stat fails here, so the count still reads bad.md: the
	// line total is a lower bound with it, never exact.
	for _, want := range []string{"~2 files · ~10 B · ~3 lines", "io errors 1"} {
		if !strings.Contains(visual, want) {
			t.Fatalf("answer =\n%s\nlacks %q", visual, want)
		}
	}
	for line := range strings.SplitSeq(visual, "\n") {
		if strings.Contains(line, "■ disk") && !strings.Contains(line, "~") {
			t.Fatalf("row = %q, want the directory a lower bound", line)
		}
	}
	var doc bytes.Buffer
	opts.Stdout, opts.Form = &doc, nil
	if err := Run(context.Background(), opts, Request{JSON: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(doc.String(), `"ioErrors":1,`) || !strings.Contains(doc.String(), `"bytesExact":false,"linesExact":false`) {
		t.Fatalf("document = %s, want one I/O error and lower-bound totals", doc.String())
	}
}
