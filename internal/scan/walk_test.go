package scan_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

func TestWalkIsScheduleIndependent(t *testing.T) {
	root := tree(t, 20, 10)
	var snaps []scan.Snapshot
	for _, workers := range []int{1, 4, 16} {
		snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: workers}, nil)
		if err != nil {
			t.Fatalf("walk with %d workers: %v", workers, err)
		}
		snaps = append(snaps, snap)
	}
	for i := 1; i < len(snaps); i++ {
		if !reflect.DeepEqual(snaps[0], snaps[i]) {
			t.Fatalf("snapshot for %d workers differs from one worker", []int{1, 4, 16}[i])
		}
	}
	if snaps[0].Files != 200 || snaps[0].Bytes == 0 {
		t.Fatalf("facts = %d files, %d bytes; want 200 files and a byte total", snaps[0].Files, snaps[0].Bytes)
	}
}

func TestDirsAreInDirSeqOrder(t *testing.T) {
	root := t.TempDir()
	file(t, root, "a/one", 10)
	file(t, root, "b/one", 30)
	file(t, root, "c/one", 30)
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 2}, nil)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	var paths []string
	for _, dir := range snap.Dirs {
		paths = append(paths, dir.Path)
	}
	want := []string{"", "b", "c", "a"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("Dirs paths = %v, want %v", paths, want)
	}
}

func TestWalkNeverOpensAFile(t *testing.T) {
	root := t.TempDir()
	path := file(t, root, "big", 1<<20)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 1}, nil)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if snap.Files != 1 || snap.Bytes != 1<<20 {
		t.Fatalf("facts = %d files, %d bytes; want 1 file and 1 MiB", snap.Files, snap.Bytes)
	}
}

// TestDeadlineReturnsSnapshot proves a deadline that passes while the walk
// is held returns the snapshot so far, with the unlisted subtrees as its
// frontier. The walk runs in a synctest bubble: the sink holds the one worker
// for 100 ms of fake time, the 20 ms deadline passes meanwhile, and the cut
// lands at the same place on any host.
func TestDeadlineReturnsSnapshot(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		file(t, root, name+"/one", 1)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		sink := &sleepSink{delay: 100 * time.Millisecond}
		snap, err := scan.New().Walk(ctx, root, scan.WalkOptions{Workers: 1}, sink)
		if err != nil {
			t.Fatalf("walk after deadline: %v", err)
		}
		if snap.Stopped != scan.StopDeadline {
			t.Fatalf("Stopped = %v, want StopDeadline", snap.Stopped)
		}
		if len(snap.Frontier) == 0 {
			t.Fatal("no frontier identifies the unfinished subtrees")
		}
		for _, path := range snap.Frontier {
			if path != "a" && path != "b" && path != "c" {
				t.Fatalf("frontier holds %q, want one of the unlisted directories", path)
			}
		}
	})
}

// TestCutWalkKeepsTheFactsItProved proves a walk cut inside a subtree reports
// the files it counted there as lower bounds, so the answer never falls below
// the work the frame has already shown (Walk.2, I1, I3).
func TestCutWalkKeepsTheFactsItProved(t *testing.T) {
	root := t.TempDir()
	file(t, root, "a/one", 5)
	file(t, root, "b/two", 7)
	file(t, root, "b/three", 11)
	file(t, root, "b/deep/four", 13)
	var snap scan.Snapshot
	var err error
	// The third observation is the listing of b, the last one the walk makes:
	// the sink holds it there, in a synctest bubble's fake time, until the
	// deadline has passed, so b/deep stays unlisted and b unfinished
	// (architecture/scan.md), on any host.
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		sink := &nthSleepSink{at: 3, delay: 500 * time.Millisecond}
		snap, err = scan.New().Walk(ctx, root, scan.WalkOptions{Workers: 1}, sink)
	})
	if err != nil {
		t.Fatalf("walk after deadline: %v", err)
	}
	if snap.Stopped != scan.StopDeadline {
		t.Fatalf("Stopped = %v, want StopDeadline", snap.Stopped)
	}
	if snap.Files != 3 || snap.Bytes != 23 {
		t.Fatalf("totals = %d files, %d bytes; want the 3 files and 23 bytes the walk counted", snap.Files, snap.Bytes)
	}
	files := 0
	for _, count := range snap.Types {
		files += count
	}
	if files != snap.Files {
		t.Fatalf("type census holds %d files, want the %d the totals report", files, snap.Files)
	}
	if got := snap.Roles[role.Other]; got != snap.Files {
		t.Fatalf("role census holds %d files, want the %d the totals report", got, snap.Files)
	}
	dirs := map[string]scan.Dir{}
	for _, dir := range snap.Dirs {
		dirs[dir.Path] = dir
	}
	b, ok := dirs["b"]
	if !ok {
		t.Fatal("b is absent from the fact set, want the directory the walk listed")
	}
	if b.Files != 2 || b.Bytes != 18 {
		t.Fatalf("b = %d files, %d bytes; want the 2 files and 18 bytes it counted", b.Files, b.Bytes)
	}
	if _, ok := dirs["b/deep"]; ok {
		t.Fatal("b/deep is in the fact set, want the subtree the cut left unlisted")
	}
}

// TestPublishCarriesTheFactsHeld proves each observation hands the sink the
// fact set the walk holds at that moment: the totals equal its counters, the
// census sums to the files it counted, and the run is declared unfinished
// (Publish.2, architecture/scan.md).
func TestPublishCarriesTheFactsHeld(t *testing.T) {
	root := t.TempDir()
	file(t, root, "a/one.txt", 5)
	file(t, root, "a/two.md", 7)
	file(t, root, "b/three.txt", 11)
	sink := &treeSink{}
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 1}, sink)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	observations := sink.updates()
	if len(observations) < 2 {
		t.Fatalf("observations = %d, want one per completed directory", len(observations))
	}
	for _, o := range observations {
		if o.snapshot.Files != int(o.progress.Files) || o.snapshot.Bytes != o.progress.Bytes {
			t.Fatalf("observation holds %d files and %d bytes, want its counters %d and %d",
				o.snapshot.Files, o.snapshot.Bytes, o.progress.Files, o.progress.Bytes)
		}
		if o.snapshot.Stopped != scan.StopDeadline {
			t.Fatalf("live snapshot Stopped = %v, want the walk declared unfinished", o.snapshot.Stopped)
		}
		files := 0
		for _, count := range o.snapshot.Types {
			files += count
		}
		if files != o.snapshot.Files {
			t.Fatalf("census holds %d files, want the %d the totals report", files, o.snapshot.Files)
		}
	}
	if got := observations[len(observations)-1].snapshot.Files; got != snap.Files {
		t.Fatalf("last observation holds %d files, want the walk's %d", got, snap.Files)
	}
	rows := false
	for _, o := range observations {
		for _, dir := range o.snapshot.Dirs {
			if dir.Path == "a" && dir.Files == 2 {
				rows = true
			}
		}
	}
	if !rows {
		t.Fatal("no observation carries directory a with the 2 files it counted")
	}
}

// TestObservationOpensTheDirectoryItIsCounting proves an observation declares
// the directory whose entries the walk is still counting: nobody else can report
// that subtree, so a frame marks its row instead of stating a final count
// (Publish.2, architecture/scan.md).
func TestObservationOpensTheDirectoryItIsCounting(t *testing.T) {
	root := t.TempDir()
	for i := range 5000 {
		file(t, root, fmt.Sprintf("flat/f%d", i), 1)
	}
	sink := &treeSink{}
	if _, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 1}, sink); err != nil {
		t.Fatalf("walk: %v", err)
	}
	counting := 0
	for _, o := range sink.updates() {
		for _, dir := range o.snapshot.Dirs {
			if dir.Path != "flat" || dir.Files == 0 || dir.Files == 5000 {
				continue
			}
			counting++
			if !slices.Contains(o.snapshot.Frontier, "flat") {
				t.Fatalf("frontier = %v, want the directory that holds the %d files it counted",
					o.snapshot.Frontier, dir.Files)
			}
		}
	}
	if counting == 0 {
		t.Fatal("no observation held the directory mid-count, want one between its batches")
	}
}

// TestInterruptIsACut proves an interrupt ends the walk like a spent
// deadline: the facts held, declared cut by an interrupt, and no error.
func TestInterruptIsACut(t *testing.T) {
	root := tree(t, 2, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	snap, err := scan.New().Walk(ctx, root, scan.WalkOptions{Workers: 2}, nil)
	if err != nil {
		t.Fatalf("an interrupt is an error: %v", err)
	}
	if snap.Stopped != scan.StopInterrupt || !slices.Contains(snap.Frontier, "") {
		t.Fatalf("snapshot = %+v, want the root open and the interrupt named", snap)
	}
}

func TestStopNamesItsCause(t *testing.T) {
	live := context.Background()
	spent, cancel := context.WithDeadline(live, time.Unix(0, 0))
	defer cancel()
	interrupted, interrupt := context.WithCancel(live)
	interrupt()
	for _, tt := range []struct {
		ctx  context.Context
		stop scan.Stop
		name string
	}{
		{live, scan.StopNone, "none"},
		{spent, scan.StopDeadline, "deadline"},
		{interrupted, scan.StopInterrupt, "interrupt"},
	} {
		if got := scan.StopOf(tt.ctx); got != tt.stop || got.String() != tt.name {
			t.Errorf("StopOf = %v (%s), want %v (%s)", got, got, tt.stop, tt.name)
		}
	}
	if got := scan.Stop(9).String(); got != "stop" {
		t.Errorf("Stop(9) = %q, want stop", got)
	}
}

func TestPermissionPolicy(t *testing.T) {
	t.Run("unreadable directory", func(t *testing.T) {
		root := t.TempDir()
		file(t, root, "ok", 3)
		file(t, root, "locked/hidden", 1)
		locked := filepath.Join(root, "locked")
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 1}, nil)
		if err != nil {
			t.Fatalf("walk: %v", err)
		}
		if snap.Files != 1 || snap.UnreadableDirs != 1 {
			t.Fatalf("facts = %d files, %d unreadable dirs; want 1 file and the refused directory", snap.Files, snap.UnreadableDirs)
		}
		if snap.Stopped != scan.StopNone {
			t.Fatalf("Stopped = %v, want a finished walk", snap.Stopped)
		}
		if !slices.Contains(snap.Frontier, "locked") {
			t.Fatalf("frontier = %v, want the refused subtree", snap.Frontier)
		}
		for _, dir := range snap.Dirs {
			if dir.Path == "locked" {
				t.Fatalf("Dirs holds the refused directory: %+v", dir)
			}
		}
	})
	t.Run("permission refused file", func(t *testing.T) {
		root := t.TempDir()
		file(t, root, "one", 3)
		if err := os.Chmod(root, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
		snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 1}, nil)
		if err != nil {
			t.Fatalf("walk: %v", err)
		}
		if snap.Files != 1 || snap.Unreadable != 1 {
			t.Fatalf("facts = %d files, %d unreadable; want 1 file counted as unreadable", snap.Files, snap.Unreadable)
		}
		if len(snap.Dirs) != 1 || len(snap.Dirs[0].Kids) != 0 {
			t.Fatalf("kids = %+v, want none: a file whose size the walk could not read is not a known child", snap.Dirs[0].Kids)
		}
		if snap.Roles[role.Other] != 1 {
			t.Fatalf("roles = %v, want the refused file in the role census", snap.Roles)
		}
	})
}

func TestRootErrors(t *testing.T) {
	walker := scan.New()
	if _, err := walker.Walk(context.Background(), filepath.Join(t.TempDir(), "missing"), scan.WalkOptions{}, nil); err == nil {
		t.Fatal("a missing root is not an error")
	}
	path := file(t, t.TempDir(), "file", 1)
	if _, err := walker.Walk(context.Background(), path, scan.WalkOptions{}, nil); err == nil {
		t.Fatal("a non-directory root is not an error")
	}
}

// TestChildStatFailure proves a child the walk cannot stat for a reason other
// than permission or a vanished path ends the walk: the first failure cancels
// the remaining workers and no snapshot is returned (Walk.7, Walk.10). A tree
// deeper than PATH_MAX gives ENAMETOOLONG.
func TestChildStatFailure(t *testing.T) {
	root := t.TempDir()
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("n", 250)
	for range 20 {
		if err := dir.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
		next, err := dir.OpenRoot(name)
		_ = dir.Close()
		if err != nil {
			t.Fatal(err)
		}
		dir = next
	}
	_ = dir.Close()
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 4}, nil)
	if err == nil || !strings.Contains(err.Error(), root) || errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("error = %v, want a stat failure naming a path below %s", err, root)
	}
	if !reflect.DeepEqual(snap, scan.Snapshot{}) {
		t.Fatalf("snapshot = %+v, want none", snap)
	}
}

// TestIOErrorBelowTheRootIsSkippedAndCounted proves an EIO below the root, as
// a failing disk returns, never ends the walk: the file or directory is
// skipped, IOErrors counts it, and its directory stays in Frontier, so every
// total above it is a lower bound. The same error at the root is a failure.
func TestIOErrorBelowTheRootIsSkippedAndCounted(t *testing.T) {
	root := t.TempDir()
	file(t, root, "a/ok.txt", 3)
	file(t, root, "a/bad.txt", 5)
	file(t, root, "b/sub/x.txt", 7)
	file(t, root, "c/y.txt", 1)
	failing := func(bad ...string) func(string) (fs.FileInfo, error) {
		return func(p string) (fs.FileInfo, error) {
			for _, b := range bad {
				if p == filepath.Join(root, b) {
					return nil, &fs.PathError{Op: "lstat", Path: p, Err: syscall.EIO}
				}
			}
			return os.Lstat(p)
		}
	}
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 4, Lstat: failing("a/bad.txt", "b")}, nil)
	if err != nil {
		t.Fatalf("Walk: %v, want the I/O errors skipped", err)
	}
	if snap.IOErrors != 2 || snap.Files != 2 || snap.Bytes != 4 || !reflect.DeepEqual(snap.Frontier, []string{"a", "b"}) {
		t.Fatalf("snapshot = %d I/O errors, %d files, %d bytes, frontier %q; want 2, 2, 4 and [a b]", snap.IOErrors, snap.Files, snap.Bytes, snap.Frontier)
	}
	snap, err = scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 4, Lstat: failing("")}, nil)
	if err == nil || !errors.Is(err, syscall.EIO) || !reflect.DeepEqual(snap, scan.Snapshot{}) {
		t.Fatalf("Walk = %v, %+v; want the root's I/O error and no snapshot", err, snap)
	}
}

// TestChildRefusedForStatIsDeclared proves a directory the walk cannot even
// stat, because its parent is not searchable, is refused, not a failure: it
// stays open and is counted, and the walk returns what it proved (Walk.7).
func TestChildRefusedForStatIsDeclared(t *testing.T) {
	root := tree(t, 60, 1)
	if err := os.Chmod(root, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 4}, nil)
	if err != nil {
		t.Fatalf("Walk: %v, want the refused children declared", err)
	}
	if snap.UnreadableDirs != 60 || len(snap.Frontier) != 60 || snap.Files != 0 {
		t.Fatalf("snapshot = %d refused, frontier %d, %d files; want 60, 60 and 0", snap.UnreadableDirs, len(snap.Frontier), snap.Files)
	}
}

// TestWalkJoinsWorkers proves every worker has exited when the walk returns:
// finished, cut by a deadline mid-walk, interrupted mid-walk, and with a
// refused directory. Each walk runs in its own synctest bubble, which fails a
// walk that leaves a goroutine behind. A cut lands mid-walk through the
// Lstat seam: one directory's stat sleeps an hour of fake time, so the other
// workers finish their band, the 1 ms deadline or interrupt fires, and its
// cancellation has reached the walk's own context before the stat returns.
// Waiting on the context's Done would not do: a context closes its Done
// before it cancels its children.
func TestWalkJoinsWorkers(t *testing.T) {
	success := tree(t, 3, 3)
	synctest.Test(t, func(t *testing.T) {
		if _, err := scan.New().Walk(t.Context(), success, scan.WalkOptions{Workers: 4}, nil); err != nil {
			t.Fatal(err)
		}
	})

	// Two levels: the cut lands while the first band is held, so the second,
	// every dNN/in, stays unlisted. The walk stats its resolved root, so the
	// held directory is matched by its name.
	big := t.TempDir()
	for i := range 40 {
		for j := range 5 {
			file(t, big, fmt.Sprintf("d%02d/in/f%02d", i, j), 1+i+j)
		}
	}
	cut := func(path string) (fs.FileInfo, error) {
		if filepath.Base(path) == "d07" {
			time.Sleep(time.Hour)
		}
		return os.Lstat(path)
	}
	for _, tt := range []struct {
		name string
		stop scan.Stop
		ctx  func(context.Context) (context.Context, context.CancelFunc)
	}{
		{"deadline", scan.StopDeadline, func(parent context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(parent, time.Millisecond)
		}},
		{"interrupt", scan.StopInterrupt, func(parent context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(parent)
			time.AfterFunc(time.Millisecond, cancel)
			return ctx, cancel
		}},
	} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := tt.ctx(t.Context())
			defer cancel()
			snap, err := scan.New().Walk(ctx, big, scan.WalkOptions{Workers: 4, Lstat: cut}, nil)
			if err != nil || snap.Stopped != tt.stop || !slices.Contains(snap.Frontier, "d07/in") || snap.Files != 0 {
				t.Fatalf("%s: snapshot = %v %v %d files, %v; want the walk cut by %v before the second level", tt.name, snap.Stopped, snap.Frontier, snap.Files, err, tt.stop)
			}
		})
	}

	broken := t.TempDir()
	locked := filepath.Join(broken, "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	synctest.Test(t, func(t *testing.T) {
		_, _ = scan.New().Walk(t.Context(), broken, scan.WalkOptions{Workers: 4}, nil)
	})
}

func TestKidsAreBounded(t *testing.T) {
	root := t.TempDir()
	sizes := map[string]int{"f01": 10, "f02": 10, "f03": 9, "f04": 8, "f05": 7, "f06": 6, "f07": 5, "f08": 4, "f09": 3, "f10": 2}
	for name, size := range sizes {
		file(t, root, name, size)
	}
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	kids := snap.Dirs[0].Kids
	if len(kids) != 6 {
		t.Fatalf("Kids holds %d children, want 6", len(kids))
	}
	want := []string{"f01", "f02", "f03", "f04", "f05", "f06"}
	var got []string
	for _, kid := range kids {
		got = append(got, kid.Name)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Kids = %v, want %v", got, want)
	}
}

func TestPresetBounds(t *testing.T) {
	procs := runtime.GOMAXPROCS(0)
	for _, tt := range []struct {
		mode    scan.Mode
		workers int
		buffer  int
		nice    int
	}{
		{scan.ModeOwl, 1, 64 << 10, 10},
		{scan.ModeDefault, 4, 256 << 10, 5},
		{scan.ModeDrone, procs, 1 << 20, 0},
		{scan.ModeHelicopter, 4 * procs, 4 << 20, 0},
	} {
		opts, ok := scan.Preset(tt.mode)
		if !ok {
			t.Fatalf("mode %d rejected", tt.mode)
		}
		if opts.Workers != tt.workers || opts.Buffer != tt.buffer || opts.Nice != tt.nice {
			t.Fatalf("mode %d = %+v, want %d workers, %d buffer, nice %d", tt.mode, opts, tt.workers, tt.buffer, tt.nice)
		}
		if opts.All {
			t.Fatalf("mode %d carries the All field: %+v", tt.mode, opts)
		}
	}
	if _, ok := scan.Preset(scan.Mode(4)); ok {
		t.Fatal("mode 4 accepted")
	}
}

func TestProgressContract(t *testing.T) {
	root := t.TempDir()
	for i := range 5000 {
		file(t, root, fmt.Sprintf("f%05d", i), 1)
	}
	sink := &recordingSink{}
	if _, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 1}, sink); err != nil {
		t.Fatal(err)
	}
	got := sink.updates()
	if len(got) < 2 {
		t.Fatalf("walk published %d updates, want at least one stride and one final", len(got))
	}
	for i, update := range got {
		if update.Phase != scan.PhaseWalk {
			t.Fatalf("update %d phase = %v, want PhaseWalk", i, update.Phase)
		}
		if update.Lines != 0 {
			t.Fatalf("update %d carries %d walk lines, want 0", i, update.Lines)
		}
		if i == 0 {
			continue
		}
		if update.Files < got[i-1].Files || update.Bytes < got[i-1].Bytes || update.Dirs < got[i-1].Dirs {
			t.Fatalf("update %d is not monotone: %+v after %+v", i, update, got[i-1])
		}
	}

	drop := &droppingSink{ch: make(chan scan.Progress, 1)}
	if _, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 1}, drop); err != nil {
		t.Fatalf("walk with a dropping sink: %v", err)
	}
	if len(drop.ch) == 0 {
		t.Fatal("the dropping sink received no update")
	}
}

func TestWalkEntryPolicy(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	target := file(t, base, "target", 4096)
	if err := os.Symlink(target, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(root, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	file(t, root, "visible", 3)
	if err := os.WriteFile(filepath.Join(root, ".hidden"), []byte("hidden"), 0o644); err != nil {
		t.Fatal(err)
	}
	walker := scan.New()
	plain, err := walker.Walk(context.Background(), root, scan.WalkOptions{Workers: 1}, nil)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if plain.Files != 1 || plain.Bytes != 3 {
		t.Fatalf("plain facts = %d files, %d bytes; want only the visible file", plain.Files, plain.Bytes)
	}
	all, err := walker.Walk(context.Background(), root, scan.WalkOptions{Workers: 1, All: true}, nil)
	if err != nil {
		t.Fatalf("walk with All: %v", err)
	}
	if all.Files != 2 || all.Bytes != 9 {
		t.Fatalf("all facts = %d files, %d bytes; want the visible and hidden files", all.Files, all.Bytes)
	}
}

func TestRootSymlinkIsResolved(t *testing.T) {
	root := t.TempDir()
	file(t, root, "one", 5)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	snap, err := scan.New().Walk(context.Background(), link, scan.WalkOptions{Workers: 1}, nil)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Root != resolved {
		t.Fatalf("Snapshot.Root = %q, want the resolved root %q", snap.Root, resolved)
	}
	if snap.Files != 1 {
		t.Fatalf("files = %d, want 1", snap.Files)
	}
}

func tree(t *testing.T, dirs, files int) string {
	t.Helper()
	root := t.TempDir()
	for i := range dirs {
		for j := range files {
			file(t, root, fmt.Sprintf("d%02d/f%02d", i, j), 1+i+j)
		}
	}
	return root
}

func file(t *testing.T, root, rel string, size int) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), size), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

type recordingSink struct {
	mu   sync.Mutex
	seen []scan.Progress
}

func (s *recordingSink) Publish(p scan.Progress) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, p)
}

func (s *recordingSink) updates() []scan.Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]scan.Progress(nil), s.seen...)
}

type droppingSink struct {
	ch chan scan.Progress
}

func (s *droppingSink) Publish(p scan.Progress) {
	select {
	case s.ch <- p:
	default:
	}
}

type sleepSink struct {
	delay time.Duration
	once  sync.Once
}

func (s *sleepSink) Publish(scan.Progress) {
	s.once.Do(func() { time.Sleep(s.delay) })
}

// observation is one progress report with the facts the sink read while the
// walk held them.
type observation struct {
	progress scan.Progress
	snapshot scan.Snapshot
}

// treeSink reads the fact set each observation carries, as a rendering sink
// does.
type treeSink struct {
	mu   sync.Mutex
	seen []observation
}

func (s *treeSink) Publish(p scan.Progress) {
	snap := scan.Snapshot{}
	if p.Tree != nil {
		snap = p.Tree()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, observation{progress: p, snapshot: snap})
}

func (s *treeSink) updates() []observation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]observation(nil), s.seen...)
}

// nthSleepSink holds the walk on the observation number at, so a test can cut a
// walk at a chosen point in the tree.
type nthSleepSink struct {
	at    int
	delay time.Duration
	mu    sync.Mutex
	seen  int
}

func (s *nthSleepSink) Publish(scan.Progress) {
	s.mu.Lock()
	s.seen++
	sleep := s.seen == s.at
	s.mu.Unlock()
	if sleep {
		time.Sleep(s.delay)
	}
}

func TestTypeCensus(t *testing.T) {
	root := t.TempDir()
	file(t, root, "a.go", 1)
	file(t, root, "b.go", 1)
	file(t, root, "c.MD", 1)
	file(t, root, "Makefile", 1)
	file(t, root, "tail.go.", 1)
	file(t, root, "x.tar.gz", 1)
	file(t, root, ".hidden.go", 1)
	file(t, root, "sub/d.go", 1)
	if err := os.MkdirAll(filepath.Join(root, "dir.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 2}, nil)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	want := map[string]int{".go": 3, ".md": 1, ".gz": 1, "": 2}
	if !reflect.DeepEqual(snap.Types, want) {
		t.Fatalf("types = %v, want %v; hidden files and directories never count", snap.Types, want)
	}
	sum := 0
	for _, files := range snap.Types {
		sum += files
	}
	if sum != snap.Files {
		t.Fatalf("types sum to %d, want the %d files the walk counted", sum, snap.Files)
	}
	var roles [role.Count]int
	roles[role.Source], roles[role.Docs], roles[role.Config], roles[role.Other] = 3, 1, 1, 2
	if snap.Roles != roles {
		t.Fatalf("roles = %v, want %v; hidden files and directories never count", snap.Roles, roles)
	}
}

func TestSkipLeavesEntriesOut(t *testing.T) {
	root := t.TempDir()
	file(t, root, "a.txt", 10)
	file(t, root, "cache/b.txt", 10)
	file(t, root, "cache/deep/c.txt", 10)
	file(t, root, "keep/d.txt", 10)
	skip := []string{filepath.Join(root, "cache"), filepath.Join(root, "keep", "d.txt")}
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 2, Skip: skip}, nil)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if snap.Files != 1 || snap.Bytes != 10 {
		t.Fatalf("facts = %d files, %d bytes; want the one file the walk may report", snap.Files, snap.Bytes)
	}
	if !reflect.DeepEqual(snap.Types, map[string]int{".txt": 1}) {
		t.Fatalf("types = %v, want the skipped files left out", snap.Types)
	}
	for _, dir := range snap.Dirs {
		if dir.Path == "cache" {
			t.Fatalf("the walk listed the skipped directory: %v", snap.Dirs)
		}
	}
}
