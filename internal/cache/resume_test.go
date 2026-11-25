package cache_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baalimago/duls/internal/cache"
	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/measure"
	"github.com/baalimago/duls/internal/scan"
)

// tree writes three directories of five files each, every file a distinct
// size, so phase 3 hashes nothing.
func tree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	n := 0
	for _, dir := range []string{"b", "c", "d"} {
		for f := range 5 {
			n++
			path := filepath.Join(root, dir, fmt.Sprintf("f%d.md", f))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(strings.Repeat("word ", n)+"[x](f0.md)\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func walked(t *testing.T, root string) scan.Snapshot {
	t.Helper()
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// store opens the test's store on a clock an hour ahead, so every file the
// test wrote is settled.
func store(t *testing.T, dir string) cache.Store {
	t.Helper()
	s, err := cache.Open(cache.Config{Dir: dir, Refresh: 24 * time.Hour, Now: func() time.Time { return time.Now().Add(time.Hour) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// opens records the files a phase opened and, once, cuts the run when it
// opens a file under cutAt.
type opens struct {
	mu     sync.Mutex
	paths  []string
	cutAt  string
	cancel context.CancelFunc
}

func (o *opens) open(path string) (*os.File, error) {
	o.mu.Lock()
	o.paths = append(o.paths, path)
	if o.cancel != nil && strings.Contains(path, o.cutAt) {
		o.cancel()
		o.cancel = nil
	}
	o.mu.Unlock()
	return scan.OpenRegular(path)
}

// firstDir is the directory of the first file opened.
func (o *opens) firstDir() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return filepath.Base(filepath.Dir(o.paths[0]))
}

func (o *opens) total() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.paths)
}

func (o *opens) under(dir string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(o.paths), func(p string) bool {
		return !strings.Contains(p, string(filepath.Separator)+dir+string(filepath.Separator))
	}))
}

// TestCountResumesWhereACutRunStopped proves a count cut after its first
// directory persists those files' facts, and the next run reuses all of them
// and measures only the rest.
func TestCountResumesWhereACutRunStopped(t *testing.T) {
	t.Parallel()
	root, dir := tree(t), t.TempDir()
	snap := walked(t, root)
	plan := measure.Plan{Root: snap.Root, Dirs: snap.Dirs}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The count visits the largest directory first, d, and is cut when it
	// opens a file of the next one.
	first := &opens{cutAt: "/c/", cancel: cancel}
	s := store(t, dir)
	cut, err := measure.New().Count(ctx, plan, measure.Options{Workers: 1, Open: first.open, Store: s})
	if err != nil || cut.Stopped == scan.StopNone || cut.Measured != 5 || first.firstDir() != "d" {
		t.Fatalf("first run = %+v, %v; want d's 5 files measured and a cut", cut, err)
	}
	s.Finish(time.Minute)

	second := &opens{}
	whole, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: second.open, Store: store(t, dir)})
	if err != nil || whole.Stopped != scan.StopNone || whole.Measured != 15 || whole.Reused != 5 {
		t.Fatalf("second run = %+v, %v; want all 15 measured, the first run's 5 reused", whole, err)
	}
	if second.under("d") != 0 || second.total() != 10 {
		t.Fatalf("the second run opened %v, want only b's and c's files", second.paths)
	}
}

// TestInspectResumesWhereACutRunStopped proves phase 3 cut after its first
// directory persists those files' facts, and the next run reuses them, its
// notes' links resolved again, and reads only the rest.
func TestInspectResumesWhereACutRunStopped(t *testing.T) {
	t.Parallel()
	root, dir := tree(t), t.TempDir()
	snap := walked(t, root)
	plan := inspect.Plan{Root: snap.Root, Dirs: snap.Dirs}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := &opens{cutAt: "/c/", cancel: cancel}
	s := store(t, dir)
	cut := inspect.New().Inspect(ctx, plan, inspect.Options{Workers: 1, Open: first.open, Store: s})
	if cut.Stopped == scan.StopNone || cut.Inspected != 5 || first.firstDir() != "d" {
		t.Fatalf("first run = %d inspected, stopped %v; want d's 5 and a cut", cut.Inspected, cut.Stopped)
	}
	s.Finish(time.Minute)

	second := &opens{}
	whole := inspect.New().Inspect(context.Background(), plan, inspect.Options{Workers: 1, Open: second.open, Store: store(t, dir)})
	fresh := inspect.New().Inspect(context.Background(), plan, inspect.Options{Workers: 1})
	if whole.Stopped != scan.StopNone || whole.Inspected != 15 {
		t.Fatalf("second run = %d inspected, stopped %v; want all 15", whole.Inspected, whole.Stopped)
	}
	if second.under("d") != 0 || second.total() != 10 {
		t.Fatalf("the second run opened %v, want only b's and c's files", second.paths)
	}
	whole.Files, fresh.Files = nil, nil
	if !reflect.DeepEqual(whole, fresh) {
		t.Fatalf("a resumed pass =\n%+v\nwant what a fresh pass proves\n%+v", whole, fresh)
	}
}

// TestRunAtAParentReusesItsSubtreesRuns proves the store is global: runs at
// a/b and a/d, then one at a, which reuses both subtrees' facts and opens
// only a/c's files.
func TestRunAtAParentReusesItsSubtreesRuns(t *testing.T) {
	t.Parallel()
	root, dir := tree(t), t.TempDir()
	for _, sub := range []string{"b", "d"} {
		snap := walked(t, filepath.Join(root, sub))
		s := store(t, dir)
		if _, err := measure.New().Count(context.Background(), measure.Plan{Root: snap.Root, Dirs: snap.Dirs}, measure.Options{Store: s}); err != nil {
			t.Fatal(err)
		}
		inspect.New().Inspect(context.Background(), inspect.Plan{Root: snap.Root, Dirs: snap.Dirs}, inspect.Options{Store: s})
		s.Finish(time.Minute)
	}
	snap := walked(t, root)
	s := store(t, dir)
	counted := &opens{}
	result, err := measure.New().Count(context.Background(), measure.Plan{Root: snap.Root, Dirs: snap.Dirs}, measure.Options{Open: counted.open, Store: s})
	if err != nil || result.Measured != 15 || result.Reused != 10 {
		t.Fatalf("count at the parent = %+v, %v; want 15 measured, 10 reused", result, err)
	}
	read := &opens{}
	facts := inspect.New().Inspect(context.Background(), inspect.Plan{Root: snap.Root, Dirs: snap.Dirs}, inspect.Options{Open: read.open, Store: s})
	if facts.Inspected != 15 {
		t.Fatalf("phase 3 at the parent inspected %d, want 15", facts.Inspected)
	}
	for name, o := range map[string]*opens{"count": counted, "phase 3": read} {
		if o.under("b")+o.under("d") != 0 || o.under("c") != 5 {
			t.Fatalf("%s at the parent opened %v, want only c's 5 files", name, o.paths)
		}
	}
}
