package measure_test

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/baalimago/duls/internal/measure"
	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

func TestDispatchOrder(t *testing.T) {
	root := t.TempDir()
	write(t, root, "b", 2)
	write(t, root, "a", 5)
	write(t, root, "c", 5)
	write(t, root, "z/f", 10)
	plan := planFor(t, root)
	log := &openLog{}
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: log.open})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(plan.Root, "a"), filepath.Join(plan.Root, "c"), filepath.Join(plan.Root, "b"), filepath.Join(plan.Root, "z", "f")}
	if !reflect.DeepEqual(log.seen(), want) {
		t.Fatalf("open order = %v, want %v", log.seen(), want)
	}
	if result.Measured != 4 {
		t.Fatalf("measured = %d, want 4", result.Measured)
	}
}

func TestDirSeqBeatsGlobalSize(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a/large", 100)
	write(t, root, "b/small", 1)
	plan := planFor(t, root)
	log := &openLog{}
	if _, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: log.open}); err != nil {
		t.Fatal(err)
	}
	seen := log.seen()
	if len(seen) != 2 || !strings.HasSuffix(seen[0], "large") {
		t.Fatalf("open order = %v, want the larger directory's files first", seen)
	}
}

func TestDenyListNeverOpens(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.PNG", 4)
	write(t, root, "e.Pdf", 4)
	write(t, root, "b.json", 4)
	write(t, root, "c", 4)
	write(t, root, "d.gz.txt", 4)
	plan := planFor(t, root)
	log := &openLog{}
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: log.open})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range log.seen() {
		if strings.HasSuffix(path, "a.PNG") || strings.HasSuffix(path, "e.Pdf") {
			t.Fatalf("the denied file %s was opened", path)
		}
	}
	if result.Skipped != 2 || result.Measured != 3 {
		t.Fatalf("skipped = %d measured = %d, want 2 and 3", result.Skipped, result.Measured)
	}
}

func TestLargeFileSkipped(t *testing.T) {
	root := t.TempDir()
	write(t, root, "sparse", 0)
	if err := os.Truncate(filepath.Join(root, "sparse"), 65<<20); err != nil {
		t.Fatal(err)
	}
	plan := planFor(t, root)
	log := &openLog{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, err := measure.New().Count(ctx, plan, measure.Options{Workers: 1, Large: 64 << 20, Open: log.open})
	if err != nil {
		t.Fatal(err)
	}
	if result.Skipped != 1 || len(log.seen()) != 0 {
		t.Fatalf("skipped = %d opens = %v, want the capped file skipped and unopened", result.Skipped, log.seen())
	}
}

func TestLargeFileMeasuredWithoutDeadline(t *testing.T) {
	root := t.TempDir()
	write(t, root, "sparse", 0)
	if err := os.Truncate(filepath.Join(root, "sparse"), 8<<20); err != nil {
		t.Fatal(err)
	}
	plan := planFor(t, root)
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.Measured != 1 || result.Skipped != 0 || result.Lines != 1 {
		t.Fatalf("result = %+v, want the large file measured without a cap", result)
	}
}

func TestChangedDuringReadIsUnknown(t *testing.T) {
	root := t.TempDir()
	write(t, root, "f", 10)
	plan := planFor(t, root)
	store := newStore()
	open := func(p string) (*os.File, error) {
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 20), 0o644); err != nil {
			return nil, err
		}
		return os.Open(p)
	}
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: open, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	if result.Unknown != 1 || result.Measured != 0 || store.offers() != 0 {
		t.Fatalf("result = %+v offers = %d, want an unknown fact and no store", result, store.offers())
	}
}

func TestSymlinkSwapRejected(t *testing.T) {
	root := t.TempDir()
	write(t, root, "f", 10)
	target := write(t, root, "target", 30)
	plan := planFor(t, root)
	store := newStore()
	open := func(p string) (*os.File, error) {
		if filepath.Base(p) != "f" {
			return os.Open(p)
		}
		if err := os.Remove(p); err != nil {
			return nil, err
		}
		if err := os.Symlink(target, p); err != nil {
			return nil, err
		}
		return os.Open(target)
	}
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: open, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	if result.Unknown != 1 || result.Measured != 1 || store.offers() != 1 {
		t.Fatalf("result = %+v offers = %d, want the swapped path rejected and the target measured", result, store.offers())
	}
}

func TestPermissionIsUnknown(t *testing.T) {
	root := t.TempDir()
	write(t, root, "f", 10)
	plan := planFor(t, root)
	open := func(string) (*os.File, error) { return nil, fs.ErrPermission }
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: open})
	if err != nil {
		t.Fatalf("permission refusal is an error: %v", err)
	}
	if result.Unknown != 1 || result.Unreadable != 1 {
		t.Fatalf("result = %+v, want one unknown unreadable file", result)
	}
}

func TestReadErrorFails(t *testing.T) {
	root := t.TempDir()
	write(t, root, "f", 10)
	plan := planFor(t, root)
	open := func(p string) (*os.File, error) { return os.OpenFile(p, os.O_WRONLY, 0) }
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: open})
	if err == nil {
		t.Fatal("a read failure is not an error")
	}
	if !reflect.DeepEqual(result, measure.Result{}) {
		t.Fatalf("result = %+v, want none", result)
	}
}

// TestDeadlineAndCancel proves a deadline spent between two directories cuts
// the count there: the facts of the directory that finished are kept whole, the
// next directory is never opened, and the cut names the deadline; a context
// already cancelled measures nothing and names the interrupt (Count.8). The
// deadline is spent at a chosen point, when the count reports the root done,
// TestIOErrorIsUnknownAndCounted proves an EIO at open, as a failing disk
// returns, does not fail the count: the file is skipped as Unknown, counted in
// IOErrors apart from the permission refusals, and the other files are still
// measured (Count.7).
func TestIOErrorIsUnknownAndCounted(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a", 10)
	write(t, root, "b", 10)
	plan := planFor(t, root)
	open := func(p string) (*os.File, error) {
		if filepath.Base(p) == "a" {
			return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.EIO}
		}
		return scan.OpenRegular(p)
	}
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 2, Open: open})
	if err != nil {
		t.Fatalf("an I/O error is an error: %v", err)
	}
	if result.Measured != 1 || result.Unknown != 1 || result.IOErrors != 1 || result.Unreadable != 0 {
		t.Fatalf("result = %+v, want b measured and a an unknown I/O error", result)
	}
}

// not by a wall clock a loaded machine can outrun.
func TestDeadlineAndCancel(t *testing.T) {
	root := t.TempDir()
	write(t, root, "one", 3)
	write(t, root, "two", 3)
	write(t, root, "sub/three", 3)
	plan := planFor(t, root)

	deadline := newTrigger(context.DeadlineExceeded)
	log := &openLog{}
	spend := spendAfterDirs{n: 1, ctx: deadline}
	result, err := measure.New().Count(deadline, plan, measure.Options{Workers: 1, Open: log.open, Sink: spend})
	if err != nil {
		t.Fatalf("deadline is an error: %v", err)
	}
	if result.Stopped != scan.StopDeadline || result.Measured != 2 {
		t.Fatalf("result = %+v, want the root's two files kept and the deadline named", result)
	}
	if seen := log.seen(); len(seen) != 2 || slices.ContainsFunc(seen, func(p string) bool { return strings.Contains(p, "three") }) {
		t.Fatalf("opened %v, want the root's files alone", seen)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err = measure.New().Count(ctx, plan, measure.Options{Workers: 1})
	if err != nil {
		t.Fatalf("an interrupt is an error: %v", err)
	}
	if result.Stopped != scan.StopInterrupt || result.Measured != 0 {
		t.Fatalf("result = %+v, want nothing measured and the interrupt named", result)
	}
}

// trigger is a context a test ends at a chosen point with a chosen cause. It
// implements AfterFunc, so a context derived from it ends in the same call as
// fire, never later on a goroutine the scheduler may delay.
type trigger struct {
	context.Context
	cause error
	mu    sync.Mutex
	done  chan struct{}
	fired bool
	after map[int]func()
	next  int
}

func newTrigger(cause error) *trigger {
	return &trigger{Context: context.Background(), cause: cause, done: make(chan struct{}), after: map[int]func(){}}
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

func (c *trigger) AfterFunc(f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fired {
		go f()
		return func() bool { return false }
	}
	id := c.next
	c.next++
	c.after[id] = f
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, pending := c.after[id]
		delete(c.after, id)
		return pending
	}
}

func (c *trigger) fire() {
	c.mu.Lock()
	if c.fired {
		c.mu.Unlock()
		return
	}
	c.fired = true
	close(c.done)
	after := c.after
	c.after = map[int]func(){}
	c.mu.Unlock()
	for _, f := range after {
		f()
	}
}

// spendAfterDirs spends the deadline once the count reports n directories
// done.
type spendAfterDirs struct {
	n   int64
	ctx *trigger
}

func (s spendAfterDirs) Publish(p scan.Progress) {
	if p.Dirs >= s.n {
		s.ctx.fire()
	}
}

func TestAccountingCloses(t *testing.T) {
	root := t.TempDir()
	write(t, root, "good.txt", 5)
	write(t, root, "pic.png", 5)
	write(t, root, "huge.dat", 100)
	locked := write(t, root, "locked.txt", 5)
	plan := planFor(t, root)
	open := func(p string) (*os.File, error) {
		if p == locked {
			return nil, fs.ErrPermission
		}
		return os.Open(p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	result, err := measure.New().Count(ctx, plan, measure.Options{Workers: 2, Large: 50, Open: open})
	if err != nil {
		t.Fatal(err)
	}
	dispatched := result.Measured + result.Skipped + result.Unknown
	if dispatched != 4 {
		t.Fatalf("accounting = %d + %d + %d = %d, want 4", result.Measured, result.Skipped, result.Unknown, dispatched)
	}
	if result.Measured != 1 || result.Skipped != 2 || result.Unknown != 1 || result.Unreadable != 1 {
		t.Fatalf("result = %+v, want 1 measured, 2 skipped, 1 unknown unreadable", result)
	}
}

// TestRolesSplitTheProof proves the role tallies hold exactly the measured
// files, their lines and the skipped files (architecture/role.md).
func TestRolesSplitTheProof(t *testing.T) {
	root := t.TempDir()
	for rel, lines := range map[string]int{"a.go": 3, "a_test.go": 2, "tests/x.py": 1, "README.md": 4, "pic.png": 9} {
		if err := os.WriteFile(write(t, root, rel, 0), []byte(strings.Repeat("l\n", lines)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := measure.New().Count(context.Background(), planFor(t, root), measure.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	var want [role.Count]role.Tally
	want[role.Source] = role.Tally{Files: 1, Lines: 3}
	want[role.Test] = role.Tally{Files: 2, Lines: 3}
	want[role.Docs] = role.Tally{Files: 1, Lines: 4}
	want[role.Other] = role.Tally{Skipped: 1}
	if result.Roles != want {
		t.Fatalf("roles = %+v, want %+v; a skipped file proves no line", result.Roles, want)
	}
	if result.Measured != 4 || result.Lines != 10 {
		t.Fatalf("result = %+v, want the tallies to sum to the totals", result)
	}
}

func TestNamedCells(t *testing.T) {
	tests := []struct {
		name    string
		dir     string
		files   int
		outside string
		inside  string
	}{
		{name: "root", files: 10, outside: "f00", inside: "f04"},
		{name: "nested", dir: "d/", files: 7, outside: "d/f00", inside: "d/f06"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for i := range tt.files {
				write(t, root, tt.dir+fmt.Sprintf("f%02d", i), i+1)
			}
			plan := planFor(t, root)
			result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 2})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Named) != 6 {
				t.Fatalf("Named holds %d cells, want the six peek cells", len(result.Named))
			}
			if _, ok := result.Named[tt.outside]; ok {
				t.Fatalf("Named holds %s, a file no row can show", tt.outside)
			}
			if _, ok := result.Named[tt.inside]; !ok {
				t.Fatalf("Named lacks %s, a cell a row prints", tt.inside)
			}
		})
	}
}

// TestCountJoinsWorkers proves every worker has exited when the count
// returns: finished, cut by a deadline mid-read, and interrupted mid-read.
// Each count runs in its own synctest bubble, which fails a count that leaves
// a goroutine behind. The cut lands mid-read through the Open seam: the 2 GiB
// file opens after an hour of fake time, by which the deadline or interrupt
// has fired and its cancellation has reached the count's own context, so the
// count stops at its first chunk.
func TestCountJoinsWorkers(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a", 3)
	write(t, root, "b", 3)
	plan := planFor(t, root)
	synctest.Test(t, func(t *testing.T) {
		if _, err := measure.New().Count(t.Context(), plan, measure.Options{Workers: 4}); err != nil {
			t.Fatal(err)
		}
	})

	big := t.TempDir()
	write(t, big, "small", 3)
	write(t, big, "big/huge", 0)
	if err := os.Truncate(filepath.Join(big, "big", "huge"), 2<<30); err != nil {
		t.Fatal(err)
	}
	bigPlan := planFor(t, big)
	for _, tt := range []struct {
		name string
		stop scan.Stop
		ctx  func(context.Context) (context.Context, context.CancelFunc)
	}{
		{"deadline", scan.StopDeadline, func(parent context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(parent, 2*time.Millisecond)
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
			open := func(path string) (*os.File, error) {
				if filepath.Base(path) == "huge" {
					time.Sleep(time.Hour)
				}
				return scan.OpenRegular(path)
			}
			result, err := measure.New().Count(ctx, bigPlan, measure.Options{Workers: 4, Open: open})
			if err != nil || result.Stopped != tt.stop || result.Measured != 1 {
				t.Fatalf("%s: Count = %+v, %v; want the huge file cut mid-read by %v and the small one kept", tt.name, result, err, tt.stop)
			}
		})
	}
}

func TestLinesAtChunkEdges(t *testing.T) {
	for _, tt := range []struct {
		name    string
		content string
		chunk   int
		lines   int64
	}{
		{"newline at the end", "a\nb\n", 2, 2},
		{"no final newline", "a\nb", 2, 2},
		{"empty", "", 2, 0},
		{"crlf", "\r\n\r\n", 2, 2},
		{"crlf without final newline", "a\r\nb", 2, 2},
		{"lf on every chunk edge", "aaaaaaaa\nbbbbbbbb\n", 4, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "f"), []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}
			plan := planFor(t, root)
			result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Chunk: tt.chunk})
			if err != nil {
				t.Fatal(err)
			}
			if result.Lines != tt.lines {
				t.Fatalf("lines = %d, want %d", result.Lines, tt.lines)
			}
		})
	}
}

func TestInterruptBeforeTheDeadlineAndFirstErrorWins(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a", 3)
	write(t, root, "b", 3)
	plan := planFor(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	cancel()
	result, err := measure.New().Count(ctx, plan, measure.Options{Workers: 2})
	if err != nil || result.Stopped != scan.StopInterrupt {
		t.Fatalf("Count = %+v, %v; want the interrupt named, not the unspent deadline", result, err)
	}

	open := func(string) (*os.File, error) { return nil, fmt.Errorf("boom: %w", fs.ErrInvalid) }
	// The bubble fails a count that leaves a worker behind after a failure.
	synctest.Test(t, func(t *testing.T) {
		if _, err := measure.New().Count(t.Context(), plan, measure.Options{Workers: 2, Open: open}); err == nil {
			t.Fatal("a worker failure is not an error")
		}
	})
}

func TestCachedFactSkipsOpen(t *testing.T) {
	root := t.TempDir()
	path := write(t, root, "f", 10)
	plan := planFor(t, root)
	store := newStore()
	store.facts[path] = 7
	log := &openLog{}
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: log.open, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	if len(log.seen()) != 0 {
		t.Fatalf("cache hit opened %v", log.seen())
	}
	if result.Measured != 1 || result.Lines != 7 || result.Reused != 1 {
		t.Fatalf("result = %+v, want the cached count and one reuse", result)
	}
	if got := result.Roles[role.Other]; got != (role.Tally{Files: 1, Lines: 7}) {
		t.Fatalf("other = %+v, want the reused fact in its role", got)
	}
}

func TestCacheReturnsMissOutsideTrustWindow(t *testing.T) {
	root := t.TempDir()
	write(t, root, "f", 10)
	plan := planFor(t, root)
	store := newStore()
	log := &openLog{}
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: log.open, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	if len(log.seen()) != 1 || result.Measured != 1 {
		t.Fatalf("opens = %v result = %+v, want a miss and a normal measurement", log.seen(), result)
	}
}

func TestFullMailboxDrops(t *testing.T) {
	root := t.TempDir()
	write(t, root, "f", 10)
	plan := planFor(t, root)
	store := newStore()
	store.drop = true
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	if result.Measured != 1 || len(result.Named) != 1 {
		t.Fatalf("result = %+v, want a complete result despite the dropped fact", result)
	}
}

func TestStoreRetainsLineCounts(t *testing.T) {
	root := t.TempDir()
	write(t, root, "f", 10)
	plan := planFor(t, root)
	store := newStore()
	first, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	log := &openLog{}
	second, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Open: log.open, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	if len(log.seen()) != 0 {
		t.Fatalf("second run opened %v", log.seen())
	}
	if second.Lines != first.Lines {
		t.Fatalf("second lines = %d, want the stored %d", second.Lines, first.Lines)
	}
}

func TestSettleWindow(t *testing.T) {
	root := t.TempDir()
	write(t, root, "f", 10)
	plan := planFor(t, root)
	store := newStore()
	store.settle = 2 * time.Second
	if _, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Store: store}); err != nil {
		t.Fatal(err)
	}
	if store.offers() == 0 {
		t.Fatal("the count offered no fact")
	}
	if len(store.persisted()) != 0 {
		t.Fatalf("a witness younger than the settle window was persisted: %v", store.persisted())
	}
}

func TestModesHaveSameMeasuredSet(t *testing.T) {
	root := t.TempDir()
	for i := range 8 {
		write(t, root, fmt.Sprintf("d%02d/f", i), i+1)
	}
	plan := planFor(t, root)
	var sets []map[string]int64
	for _, workers := range []int{1, 4, 16} {
		store := newStore()
		if _, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: workers, Store: store}); err != nil {
			t.Fatal(err)
		}
		sets = append(sets, store.factSet())
	}
	for i := 1; i < len(sets); i++ {
		if !reflect.DeepEqual(sets[i], sets[0]) {
			t.Fatalf("workers %d stored %v, want %v", []int{1, 4, 16}[i], sets[i], sets[0])
		}
	}
}

func TestCountProgressContract(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a/one", 3)
	write(t, root, "b/two", 3)
	write(t, root, "c/three", 3)
	plan := planFor(t, root)
	sink := &recordingSink{}
	now := time.Unix(0, 0)
	advance := func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	if _, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Sink: sink, Now: advance}); err != nil {
		t.Fatal(err)
	}
	got := sink.updates()
	if len(got) < 2 {
		t.Fatalf("published %d updates, want per-file and per-directory progress", len(got))
	}
	walkBytes := plan.Dirs[0].Bytes
	for i, update := range got {
		if update.Phase != scan.PhaseCount {
			t.Fatalf("update %d phase = %v, want PhaseCount", i, update.Phase)
		}
		if update.Bytes != walkBytes {
			t.Fatalf("update %d bytes = %d, want the walk total %d", i, update.Bytes, walkBytes)
		}
		if i == 0 {
			continue
		}
		if update.Files < got[i-1].Files || update.Lines < got[i-1].Lines || update.Dirs < got[i-1].Dirs {
			t.Fatalf("update %d is not monotone: %+v after %+v", i, update, got[i-1])
		}
	}
}

func write(t *testing.T, root, rel string, size int) string {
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

func planFor(t *testing.T, root string) measure.Plan {
	t.Helper()
	snap, err := scan.New().Walk(context.Background(), root, scan.WalkOptions{Workers: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return measure.Plan{Root: snap.Root, Dirs: snap.Dirs}
}

type openLog struct {
	mu    sync.Mutex
	paths []string
}

func (l *openLog) open(path string) (*os.File, error) {
	l.mu.Lock()
	l.paths = append(l.paths, path)
	l.mu.Unlock()
	return os.Open(path)
}

func (l *openLog) seen() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.paths...)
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

type store struct {
	mu       sync.Mutex
	facts    map[string]int64
	offered  int
	drop     bool
	settle   time.Duration
	retained []measure.Fact
}

func newStore() *store {
	return &store{facts: map[string]int64{}}
}

func (s *store) LinesIn(dir string) measure.HeldLines {
	return heldDir{s: s, dir: dir}
}

// heldDir answers for one directory from the fake store's facts.
type heldDir struct {
	s   *store
	dir string
}

func (h heldDir) Lines(name string, w scan.Witness) (int64, bool) {
	path := filepath.Join(h.dir, name)
	info, err := os.Lstat(path)
	if err != nil || scan.WitnessOf(info) != w {
		return 0, false
	}
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	lines, ok := h.s.facts[path]
	return lines, ok
}

func (s *store) StoreFact(f measure.Fact) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offered++
	if s.drop {
		return
	}
	if s.settle > 0 && time.Since(f.W.Change) < s.settle {
		return
	}
	s.facts[f.Path] = f.Lines
	s.retained = append(s.retained, f)
}

func (s *store) offers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.offered
}

func (s *store) persisted() []measure.Fact {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]measure.Fact(nil), s.retained...)
}

func (s *store) factSet() map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int64{}
	maps.Copy(out, s.facts)
	return out
}

// TestExcludedFileIsNeverDispatched proves the count leaves out what the walk
// left out, before the deny-list, so an excluded file is neither opened nor
// skipped (architecture/measure.md).
func TestExcludedFileIsNeverDispatched(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.md", 4)
	write(t, root, "b.log", 4)
	write(t, root, "c.png", 4)
	plan := planFor(t, root)
	exclude, err := scan.NewExclude([]string{"*.log", "*.png"})
	if err != nil {
		t.Fatal(err)
	}
	log := &openLog{}
	result, err := measure.New().Count(context.Background(), plan, measure.Options{Workers: 1, Exclude: exclude, Open: log.open})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(plan.Root, "a.md")}; !reflect.DeepEqual(log.seen(), want) {
		t.Fatalf("opens = %v, want only %v", log.seen(), want)
	}
	if result.Measured != 1 || result.Skipped != 0 || result.Unknown != 0 {
		t.Fatalf("result = %+v, want one measured file and nothing skipped", result)
	}
}

// TestSwappedFileIsMissedAndNeverWaitedOn proves a file swapped for a FIFO or a
// symlink, or removed, between the count's listing and its open is unknown at
// once: scan.OpenRegular never blocks in open(2) and never follows the link.
func TestSwappedFileIsMissedAndNeverWaitedOn(t *testing.T) {
	root := t.TempDir()
	write(t, root, "fifo.txt", 4)
	write(t, root, "link.txt", 5)
	write(t, root, "gone.txt", 6)
	kept := write(t, root, "kept.txt", 7)
	plan := planFor(t, root)
	open := func(p string) (*os.File, error) {
		var err error
		switch filepath.Base(p) {
		case "fifo.txt":
			if err = os.Remove(p); err == nil {
				err = syscall.Mkfifo(p, 0o644)
			}
		case "link.txt":
			if err = os.Remove(p); err == nil {
				err = os.Symlink(kept, p)
			}
		case "gone.txt":
			err = os.Remove(p)
		}
		if err != nil {
			return nil, err
		}
		return scan.OpenRegular(p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := measure.New().Count(ctx, plan, measure.Options{Workers: 2, Open: open})
	if err != nil {
		t.Fatalf("a swapped file is an error: %v", err)
	}
	if result.Measured != 1 || result.Unknown != 3 || result.Unreadable != 0 || result.Stopped != scan.StopNone {
		t.Fatalf("result = %+v, want kept.txt measured and the three others unknown", result)
	}
}

// TestDirectoryChangedSinceTheWalkIsAFact proves the count lists only what
// the walk listed: a directory removed, swapped for a file or a FIFO, refused,
// or whose entries changed since the walk is skipped, its walk-counted files
// are Unknown, and the run goes on without an error: Measured and Unknown
// still sum to the walk's ten files.
func TestDirectoryChangedSinceTheWalkIsAFact(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"keep/a", "gone/a", "gone/b", "file/a", "fifo/a", "refused/a", "refused/b", "refused/c", "grown/a", "nested/x/a"} {
		write(t, root, rel, 3)
	}
	plan := planFor(t, root)
	for _, gone := range []string{"gone", "file", "fifo", "nested"} {
		if err := os.RemoveAll(filepath.Join(root, gone)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "refused"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "refused"), 0o755) })
	write(t, root, "grown/b", 3)
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, changed := range []string{"grown", "."} {
		if err := os.Chtimes(filepath.Join(root, changed), old, old); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := measure.New().Count(ctx, plan, measure.Options{Workers: 2})
	if err != nil {
		t.Fatalf("a directory changed since the walk is an error: %v", err)
	}
	if result.Measured != 1 || result.Unknown != 9 || result.ChangedDirs != 8 || result.Stopped != scan.StopNone {
		t.Fatalf("result = %+v, want keep/a measured, 9 unknown in 8 skipped directories (the root's entries changed too)", result)
	}
}
