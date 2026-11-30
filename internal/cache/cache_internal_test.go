package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/measure"
	"github.com/baalimago/duls/internal/scan"
)

// later is a clock an hour ahead, so every witness a test writes is settled.
func later() time.Time { return time.Now().Add(time.Hour) }

func open(t *testing.T, dir string) *store {
	t.Helper()
	s, err := Open(Config{Dir: dir, Refresh: 24 * time.Hour, Now: later})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s.(*store)
}

// witness is a file's witness from 1998, settled on the wall clock and on a
// synctest bubble's clock, which starts in 2000.
func witness(i int) scan.Witness {
	mod := time.Unix(900_000_000+int64(i), 123)
	return scan.Witness{Dev: 42, Ino: uint64(1000 + i), Size: int64(10 + i), Mod: mod, Change: mod.Add(time.Millisecond)}
}

// TestStoreKeepsEveryFactARunOffers proves the writer persists every fact a
// run offers: 50 000 line counts over 500 directories and phase 3's facts for
// some of them, merged per file, read back by directory after a reopen.
func TestStoreKeepsEveryFactARunOffers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := open(t, dir)
	for i := range 50_000 {
		path := fmt.Sprintf("/tree/d%03d/f%05d.go", i%500, i)
		s.StoreFact(measure.Fact{Path: path, Lines: int64(i), W: witness(i)})
		if i%7 == 0 {
			s.StoreFile(inspect.FileFact{Path: path, W: witness(i), Facts: inspect.FileFacts{
				Read: true, Kind: inspect.Text, Prose: true, Words: int64(i), Tasks: 1, Links: []string{"../a.md"},
			}})
		}
		if i%11 == 0 {
			s.StoreFile(inspect.FileFact{Path: path, W: witness(i), Facts: inspect.FileFacts{Hashed: true, Sum: [32]byte{byte(i)}}})
		}
	}
	s.Finish(time.Minute)
	again := open(t, dir)
	dirs := map[int]held{}
	for d := range 500 {
		dirs[d] = again.heldIn(fmt.Sprintf("/tree/d%03d", d))
	}
	for i := range 50_000 {
		held := dirs[i%500]
		name := fmt.Sprintf("f%05d.go", i)
		if lines, ok := held.Lines(name, witness(i)); !ok || lines != int64(i) {
			t.Fatalf("%s: lines = %d, %v; want %d", name, lines, ok, i)
		}
		facts, ok := held.File(name, witness(i))
		if want := i%7 == 0 || i%11 == 0; ok != want {
			t.Fatalf("%s: facts held = %v, want %v", name, ok, want)
		}
		if i%7 == 0 && (!facts.Read || facts.Words != int64(i) || len(facts.Links) != 1 || facts.Links[0] != "../a.md") {
			t.Fatalf("%s: facts = %+v, want the prose", name, facts)
		}
		if i%11 == 0 && (!facts.Hashed || facts.Sum[0] != byte(i)) {
			t.Fatalf("%s: facts = %+v, want the sum", name, facts)
		}
	}
}

// TestLookupsMissOnAnotherWitnessOrAnOldFact proves a fact holds only for its
// witness and only within the trust window.
func TestLookupsMissOnAnotherWitnessOrAnOldFact(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := open(t, dir)
	s.StoreFact(measure.Fact{Path: "/t/a/x", Lines: 3, W: witness(1)})
	s.Finish(time.Minute)
	again := open(t, dir)
	if _, ok := again.heldIn("/t/a").Lines("x", witness(2)); ok {
		t.Fatal("another witness was a hit")
	}
	stale, err := Open(Config{Dir: dir, Refresh: time.Minute, Now: func() time.Time { return later().Add(time.Hour) }})
	if err != nil {
		t.Fatal(err)
	}
	defer stale.Close()
	if _, ok := stale.LinesIn("/t/a").Lines("x", witness(1)); ok {
		t.Fatal("a fact outside the trust window was a hit")
	}
}

// TestTornRecordIsIgnored proves a record cut short by a crash, or bytes that
// fail their checksum, end the log there: the records before it read back,
// and the next append cuts the torn tail so its records are reachable.
func TestTornRecordIsIgnored(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := open(t, dir)
	s.StoreFact(measure.Fact{Path: "/t/a/x", Lines: 3, W: witness(1)})
	s.Finish(time.Minute)
	log := shardPath(dir, shardOf("/t/a"))
	whole, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	s = open(t, dir)
	s.StoreFact(measure.Fact{Path: "/t/a/y", Lines: 4, W: witness(2)})
	s.Finish(time.Minute)
	grown, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for name, torn := range map[string][]byte{
		"cut short":      grown[:len(grown)-3],
		"a bad checksum": append(append([]byte{}, whole...), corrupt(grown[len(whole):])...),
	} {
		if err := os.WriteFile(log, torn, 0o600); err != nil {
			t.Fatal(err)
		}
		again := open(t, dir)
		held := again.heldIn("/t/a")
		if lines, ok := held.Lines("x", witness(1)); !ok || lines != 3 {
			t.Fatalf("%s: the record before the tear = %d, %v; want 3", name, lines, ok)
		}
		if _, ok := held.Lines("y", witness(2)); ok {
			t.Fatalf("%s: the torn record was read", name)
		}
		again.StoreFact(measure.Fact{Path: "/t/a/z", Lines: 5, W: witness(3)})
		again.Finish(time.Minute)
		if lines, ok := open(t, dir).heldIn("/t/a").Lines("z", witness(3)); !ok || lines != 5 {
			t.Fatalf("%s: a record appended after the tear = %d, %v; want 5", name, lines, ok)
		}
	}
}

func corrupt(frame []byte) []byte {
	out := append([]byte{}, frame...)
	out[len(out)-1] ^= 0xff
	return out
}

// dirsIn returns n directory paths that land in shard idx.
func dirsIn(idx, n int, prefix string) []string {
	var dirs []string
	for i := 0; len(dirs) < n; i++ {
		d := fmt.Sprintf("%s/d%05d", prefix, i)
		if shardOf(d) == idx {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// fill writes a shard's log directly, 60 line counts per directory, the i-th
// directory written at at(i), so no writer compacts it while it fills.
func fill(t *testing.T, dir string, idx int, dirs []string, at func(int) time.Time) {
	t.Helper()
	var log []byte
	for i, d := range dirs {
		entries := map[string]*entry{}
		for f := range 60 {
			entries[fmt.Sprintf("%s%02d", strings.Repeat("n", 20), f)] = &entry{w: witness(f), at: at(i), lines: int64(f), hasLines: true}
		}
		log = append(log, encodeDir(d, entries)...)
	}
	if err := os.WriteFile(shardPath(dir, idx), log, 0o600); err != nil {
		t.Fatal(err)
	}
}

func size(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

// TestShardOverItsCapEvictsTheLeastRecentDirectories proves a shard over
// 1 MiB is compacted to at most 7/8 of it, keeping the directories written
// most recently and dropping the oldest whole.
func TestShardOverItsCapEvictsTheLeastRecentDirectories(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dirs := dirsIn(7, 500, "/cap")
	base := later()
	fill(t, dir, 7, dirs, func(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) })
	s := open(t, dir)
	s.Close() // no writer compacts the shard under the test
	sh := &s.shards[7]
	if got := size(t, sh.path); got <= shardCap {
		t.Fatalf("shard = %d bytes; want it over its cap before compaction", got)
	}
	if err := sh.compact(shardLow, dir, base.Add(time.Hour*24), 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := size(t, sh.path); got > shardLow || got < shardLow-recordCap {
		t.Fatalf("compacted shard = %d bytes; want it just under %d", got, shardLow)
	}
	newest, oldest := dirs[len(dirs)-1], dirs[0]
	if sh.dirs[newest] == nil || sh.dirs[oldest] != nil {
		t.Fatalf("kept newest %v, oldest %v; want the newest kept and the oldest evicted", sh.dirs[newest] != nil, sh.dirs[oldest] != nil)
	}
	if got := len(sh.dirs[newest].spans); got != 1 {
		t.Fatalf("the newest directory holds %d records, want one", got)
	}
}

// TestCompactionDropsExpiredFactsBeforeAnyEviction proves expired facts are
// dead weight: a compaction drops every fact older than the trust window
// first, even when the shard fits, and keeps every fresh one.
func TestCompactionDropsExpiredFactsBeforeAnyEviction(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dirs := dirsIn(9, 20, "/exp")
	now := later()
	window := 7 * 24 * time.Hour
	fill(t, dir, 9, dirs, func(i int) time.Time {
		if i%2 == 0 {
			return now.Add(-window - time.Hour)
		}
		return now.Add(-time.Hour)
	})
	s := open(t, dir)
	s.Close()
	sh := &s.shards[9]
	if !sh.due(now, window) {
		t.Fatal("a shard holding expired records is not due for compaction")
	}
	if err := sh.compact(shardLow, dir, now, window); err != nil {
		t.Fatal(err)
	}
	for i, d := range dirs {
		if kept := sh.dirs[d] != nil; kept != (i%2 == 1) {
			t.Fatalf("%s kept = %v, want only the fresh directories kept", d, kept)
		}
	}
}

// TestTrustWindowIsSevenDays proves a stored fact is reused for the default
// window of 7 days, and only that long, on a fake clock.
func TestTrustWindowIsSevenDays(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	written := later()
	clock := func(at time.Time) Config {
		return Config{Dir: dir, Refresh: 7 * 24 * time.Hour, Now: func() time.Time { return at }}
	}
	s, err := Open(clock(written))
	if err != nil {
		t.Fatal(err)
	}
	s.StoreFact(measure.Fact{Path: "/week/a/x", Lines: 3, W: witness(1)})
	s.Finish(time.Minute)
	for _, tt := range []struct {
		after time.Duration
		hit   bool
	}{{6 * 24 * time.Hour, true}, {7*24*time.Hour - time.Second, true}, {7 * 24 * time.Hour, false}} {
		s, err := Open(clock(written.Add(tt.after)))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := s.LinesIn("/week/a").Lines("x", witness(1)); ok != tt.hit {
			t.Errorf("after %v: hit = %v, want %v", tt.after, ok, tt.hit)
		}
		s.Close()
	}
}

// TestTouchKeepsAReusedDirectoryRecent proves a directory one run reuses and
// does not rewrite is touched, once, and the next process ranks it by that
// touch: eviction drops a directory written later but never reused. A
// directory the run also wrote gets no touch, and neither does one reused
// again within touchEvery of its last touch.
func TestTouchKeepsAReusedDirectoryRecent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dirs := dirsIn(11, 3, "/touch")
	reused, unused, rewritten := dirs[0], dirs[1], dirs[2]
	at := later()
	clock := func() time.Time { return at }
	cfg := Config{Dir: dir, Refresh: 7 * 24 * time.Hour, Now: func() time.Time { return clock() }}
	s, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{reused, rewritten} {
		s.StoreFact(measure.Fact{Path: d + "/x", Lines: 1, W: witness(1)})
	}
	s.Finish(time.Minute)
	at = at.Add(time.Hour)
	s, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.StoreFact(measure.Fact{Path: unused + "/x", Lines: 1, W: witness(1)})
	s.Finish(time.Minute)

	at = at.Add(time.Hour)
	s, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, ok := s.LinesIn(reused).Lines("x", witness(1)); !ok {
			t.Fatal("the reused directory's fact is a miss")
		}
	}
	if _, ok := s.LinesIn(rewritten).Lines("x", witness(1)); !ok {
		t.Fatal("the rewritten directory's fact is a miss")
	}
	s.StoreFact(measure.Fact{Path: rewritten + "/y", Lines: 2, W: witness(2)})
	s.Finish(time.Minute)

	at = at.Add(10 * time.Minute)
	soon, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := soon.LinesIn(reused).Lines("x", witness(1)); !ok {
		t.Fatal("the reused directory's fact is a miss")
	}
	soon.Finish(time.Minute)
	at = at.Add(-10 * time.Minute)

	next := open(t, dir)
	next.Close()
	sh := &next.shards[11]
	sh.mu.Lock()
	sh.load()
	touches, last := len(sh.dirs[reused].spans)-1, sh.dirs[reused].last
	rewrites := len(sh.dirs[rewritten].spans)
	sh.mu.Unlock()
	if touches != 1 || !last.Equal(at) || rewrites != 2 {
		t.Fatalf("reused dir: %d touches, last %v; rewritten dir: %d records; want 1 touch at %v and no touch on the rewritten one", touches, last, rewrites, at)
	}
	frame := int64(len(encodeTouch(reused, at)))
	keep := frame + int64(len(encodeDir(reused, map[string]*entry{"x": {w: witness(1), at: at, lines: 1, hasLines: true}})))
	if err := sh.compact(keep+int64(len(encodeDir(rewritten, map[string]*entry{"x": {w: witness(1), at: at, lines: 1, hasLines: true}, "y": {w: witness(2), at: at, lines: 2, hasLines: true}}))), dir, at, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if sh.dirs[reused] == nil || sh.dirs[unused] != nil {
		t.Fatalf("kept reused %v, unused %v; want the touched directory kept over the one written later", sh.dirs[reused] != nil, sh.dirs[unused] != nil)
	}
}

// TestTailSkipsABatchThatWouldOverfillItsShard proves the tail never takes a
// shard past its cap: a batch that does not fit is skipped and not cached,
// while a batch for another shard is written. The store runs in a synctest
// bubble, so the writer's tick cannot drain the batch, and compact the
// shard, before the tail: on a loaded host's wall clock it could.
func TestTailSkipsABatchThatWouldOverfillItsShard(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		full := dirsIn(13, 419, "/full")
		base := later()
		fill(t, dir, 13, full, func(int) time.Time { return base })
		before := size(t, shardPath(dir, 13))
		if before > shardCap || before < shardCap-4<<10 {
			t.Fatalf("the full shard holds %d bytes, want just under %d", before, shardCap)
		}
		s := open(t, dir)
		spill := dirsIn(13, 420, "/full")[419]
		other := dirsIn(14, 1, "/other")[0]
		for f := range 200 {
			s.StoreFact(measure.Fact{Path: fmt.Sprintf("%s/%s%03d", spill, strings.Repeat("s", 20), f), Lines: 1, W: witness(f)})
		}
		s.StoreFact(measure.Fact{Path: other + "/x", Lines: 1, W: witness(1)})
		s.Finish(time.Minute)
		if after := size(t, shardPath(dir, 13)); after != before {
			t.Fatalf("the full shard went from %d to %d bytes in the tail", before, after)
		}
		again := open(t, dir)
		if _, ok := again.LinesIn(other).Lines("x", witness(1)); !ok {
			t.Fatal("the batch for another shard was not written")
		}
		if _, ok := again.LinesIn(spill).Lines(strings.Repeat("s", 20)+"000", witness(0)); ok {
			t.Fatal("the batch that would overfill its shard was cached")
		}
	})
}

// TestIdleWriterHealsAShardOverItsCap proves a writer with nothing to write
// still compacts a shard an older binary or a crash left over its cap, at its
// first tick. The store runs in a synctest bubble: fake time reaches the
// writer's tick, and Wait returns once the writer has compacted and waits
// again.
func TestIdleWriterHealsAShardOverItsCap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		base := later()
		fill(t, dir, 17, dirsIn(17, 500, "/heal"), func(i int) time.Time { return base.Add(time.Duration(i) * time.Second) })
		if got := size(t, shardPath(dir, 17)); got <= shardCap {
			t.Fatalf("shard = %d bytes, want it over its cap", got)
		}
		open(t, dir)
		synctest.Wait()
		if got := size(t, shardPath(dir, 17)); got <= shardCap {
			t.Fatalf("shard = %d bytes before the writer's first tick, want it untouched", got)
		}
		time.Sleep(writeEvery)
		synctest.Wait()
		if got := size(t, shardPath(dir, 17)); got > shardLow {
			t.Fatalf("an idle writer left the shard at %d bytes after its first tick, want at most %d", got, shardLow)
		}
	})
}

// TestStoreNeverExceedsItsCapByMoreThanABatchPerShard proves the hard cap: a
// run that offers far more than a shard holds leaves every shard within its
// cap plus one 64 KiB batch, so the store within 256 MiB plus one batch per
// shard.
func TestStoreNeverExceedsItsCapByMoreThanABatchPerShard(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := open(t, dir)
	for i, d := range dirsIn(19, 1200, "/flood") {
		for f := range 60 {
			s.StoreFact(measure.Fact{Path: fmt.Sprintf("%s/%s%02d", d, strings.Repeat("f", 20), f), Lines: int64(i), W: witness(f)})
		}
	}
	s.Finish(time.Minute)
	var total int64
	for idx := range shardCount {
		info, err := os.Stat(shardPath(dir, idx))
		if err != nil {
			continue
		}
		if info.Size() > shardCap+batchCap {
			t.Fatalf("shard %d holds %d bytes, want at most %d", idx, info.Size(), shardCap+batchCap)
		}
		total += info.Size()
	}
	if total > shardCount*(shardCap+batchCap) || size(t, shardPath(dir, 19)) <= shardLow {
		t.Fatalf("store = %d bytes, shard 19 = %d; want the flooded shard full and the store within its bound", total, size(t, shardPath(dir, 19)))
	}
}

// TestLargeDirectoryIsSplitIntoRecordsUnder64KiB proves no record exceeds
// recordCap, however many files one directory holds.
func TestLargeDirectoryIsSplitIntoRecordsUnder64KiB(t *testing.T) {
	t.Parallel()
	entries := map[string]*entry{}
	var names []string
	for i := range 20_000 {
		name := fmt.Sprintf("file-%05d.go", i)
		names = append(names, name)
		entries[name] = &entry{w: witness(i), at: later(), lines: 1, hasLines: true}
	}
	frames := encodeRecords("/big", later(), names, entries)
	records := 0
	for off := 0; off < len(frames); records++ {
		chunk := cut(frames[off:], 1)
		if len(chunk) > recordCap {
			t.Fatalf("a record of %d bytes, want at most %d", len(chunk), recordCap)
		}
		off += len(chunk)
	}
	held := map[string]*entry{}
	for off := 0; off < len(frames); {
		chunk := cut(frames[off:], 1)
		if !decodeRecord(chunk[frameHead:], held) {
			t.Fatal("a record does not decode")
		}
		off += len(chunk)
	}
	if records < 2 || len(held) != 20_000 {
		t.Fatalf("%d records holding %d files, want several holding 20000", records, len(held))
	}
}

// TestNoRecordPassesItsCap proves the writer never frames a record over
// recordCap, which the reader would take for a torn tail: a note whose links
// alone pass the cap keeps its line count and sum and loses what reading it
// proved, a miss, and the records beside it still read.
func TestNoRecordPassesItsCap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := open(t, dir)
	links := make([]string, 0, 4000)
	for i := range 4000 {
		links = append(links, fmt.Sprintf("notes/meeting-%04d.md", i))
	}
	sum := [32]byte{7}
	s.StoreFact(measure.Fact{Path: "/k/big.md", Lines: 7, W: witness(1)})
	s.StoreFile(inspect.FileFact{Path: "/k/big.md", W: witness(1), Facts: inspect.FileFacts{
		Read: true, Kind: inspect.Text, Prose: true, Words: 9000, Links: links, Hashed: true, Sum: sum,
	}})
	s.StoreFile(inspect.FileFact{Path: "/k/small.md", W: witness(2), Facts: inspect.FileFacts{Read: true, Kind: inspect.Text, Prose: true, Words: 3}})
	s.Finish(time.Minute)
	log, err := os.ReadFile(shardPath(dir, shardOf("/k")))
	if err != nil {
		t.Fatal(err)
	}
	for off := 0; off < len(log); {
		chunk := cut(log[off:], 1)
		if len(chunk)-frameHead > recordCap {
			t.Fatalf("a record of %d bytes, want at most %d", len(chunk)-frameHead, recordCap)
		}
		off += len(chunk)
	}
	again := open(t, dir).heldIn("/k")
	if lines, ok := again.Lines("big.md", witness(1)); !ok || lines != 7 {
		t.Fatalf("big.md lines = %d, %v; want them kept", lines, ok)
	}
	if got, ok := again.File("big.md", witness(1)); !ok || got.Read || !got.Hashed || got.Sum != sum {
		t.Fatalf("big.md = %+v, %v; want its sum kept and its read facts a miss", got, ok)
	}
	if got, ok := again.File("small.md", witness(2)); !ok || !got.Read || got.Words != 3 {
		t.Fatalf("small.md = %+v, %v; want the entry beside the large one read", got, ok)
	}
}

// TestOffersNeverWaitOnASlowDisk proves a writer stuck in an append never
// holds up the scan: offers keep returning, the queue keeps its bound by not
// persisting, and the tail returns when its budget is spent.
func TestOffersNeverWaitOnASlowDisk(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	release := make(chan struct{})
	var stuck sync.Once
	blocked := make(chan struct{})
	s, err := Open(Config{Dir: dir, Refresh: time.Hour, Now: later, After: func(time.Duration) <-chan time.Time {
		c := make(chan time.Time)
		close(c)
		return c
	}})
	if err != nil {
		t.Fatal(err)
	}
	st := s.(*store)
	st.write = func(f *os.File, b []byte) (int, error) {
		stuck.Do(func() { close(blocked) })
		<-release
		return f.Write(b)
	}
	st.queue.mu.Lock()
	st.queue.limit = 4 * wakeAt
	st.queue.mu.Unlock()
	defer func() {
		close(release)
		<-st.exited
	}()
	path := func(i int) string { return fmt.Sprintf("/slow/d%04d/%s%06d", i%1000, strings.Repeat("x", 40), i) }
	for i := range 20_000 {
		s.StoreFact(measure.Fact{Path: path(i), Lines: 1, W: witness(i)})
	}
	<-blocked
	for i := range 100_000 {
		s.StoreFact(measure.Fact{Path: path(i), Lines: 1, W: witness(i)})
	}
	st.queue.mu.Lock()
	bytes, dropped := st.queue.bytes, st.queue.dropped
	st.queue.mu.Unlock()
	if bytes > 4*wakeAt || dropped == 0 {
		t.Fatalf("queue = %d bytes, %d dropped; want it at its bound with offers not persisted", bytes, dropped)
	}
	s.Finish(time.Second)
}

// TestTailReturnsByItsBudget proves the tail waits for a stuck writer exactly
// its budget, and returns at once when the writer has drained. The stores run
// in a synctest bubble on its fake clock, the default one, so the budget is
// measured, not raced.
func TestTailReturnsByItsBudget(t *testing.T) {
	t.Parallel()
	dir, quickDir := t.TempDir(), t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s, err := Open(Config{Dir: dir, Refresh: time.Hour, Now: later})
		if err != nil {
			t.Fatal(err)
		}
		st := s.(*store)
		release := make(chan struct{})
		st.write = func(f *os.File, b []byte) (int, error) {
			<-release
			return f.Write(b)
		}
		s.StoreFact(measure.Fact{Path: "/tail/a/x", Lines: 1, W: witness(1)})
		start := time.Now()
		finished := make(chan struct{})
		go func() {
			s.Finish(time.Second)
			close(finished)
		}()
		time.Sleep(time.Second - time.Nanosecond)
		synctest.Wait()
		select {
		case <-finished:
			t.Fatal("the tail returned before its budget with the writer stuck")
		default:
		}
		<-finished
		if took := time.Since(start); took != time.Second {
			t.Fatalf("the tail returned after %v, want exactly its budget of 1s", took)
		}
		close(release)
		<-st.exited

		quick, err := Open(Config{Dir: quickDir, Refresh: time.Hour, Now: later})
		if err != nil {
			t.Fatal(err)
		}
		quick.StoreFact(measure.Fact{Path: "/tail/b/x", Lines: 1, W: witness(1)})
		start = time.Now()
		quick.Finish(time.Second)
		if took := time.Since(start); took != 0 {
			t.Fatalf("the tail of a drained writer took %v, want it at once", took)
		}
	})
}

// TestIdleWriterFoldsADirectorysRecords proves a shard whose directories hold
// more records than fragmented is compacted by an idle writer into one record
// per directory, its facts merged.
func TestIdleWriterFoldsADirectorysRecords(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for range 3 {
		s := open(t, dir)
		s.StoreFact(measure.Fact{Path: "/frag/a/x", Lines: 1, W: witness(1)})
		s.StoreFile(inspect.FileFact{Path: "/frag/a/x", W: witness(1), Facts: inspect.FileFacts{Read: true, Kind: inspect.Code}})
		s.Finish(time.Minute)
	}
	s := open(t, dir)
	s.compactIdle()
	sh := &s.shards[shardOf("/frag/a")]
	if got := len(sh.dirs["/frag/a"].spans); got != 1 {
		t.Fatalf("records = %d after an idle compaction, want 1", got)
	}
	held := s.heldIn("/frag/a")
	if lines, ok := held.Lines("x", witness(1)); !ok || lines != 1 {
		t.Fatalf("lines = %d, %v; want 1", lines, ok)
	}
	if facts, ok := held.File("x", witness(1)); !ok || facts.Kind != inspect.Code {
		t.Fatalf("facts = %+v, %v; want the kind", facts, ok)
	}
}

// TestDisabledStoreMissesAndWritesNothing proves -r 0, an empty directory and
// a root inside the store each give a store that misses and writes nothing.
func TestDisabledStoreMissesAndWritesNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, c := range map[string]Config{
		"refresh 0":         {Dir: dir, Refresh: 0},
		"no directory":      {Refresh: time.Hour},
		"root in the store": {Dir: dir, Root: filepath.Join(dir, "inside"), Refresh: time.Hour},
	} {
		s, err := Open(c)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s.StoreFact(measure.Fact{Path: "/off/a", Lines: 1, W: witness(1)})
		s.Finish(time.Second)
		if _, ok := s.LinesIn("/off").Lines("a", witness(1)); ok {
			t.Fatalf("%s: a disabled store was a hit", name)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a disabled store wrote %d entries", len(entries))
	}
}

func TestInsideComparesPaths(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		child, parent string
		want          bool
	}{{"/a/b", "/a", true}, {"/a", "/a", true}, {"/ab", "/a", false}, {"/a", "/a/b", false}} {
		if got := Inside(tt.child, tt.parent); got != tt.want {
			t.Errorf("Inside(%s, %s) = %v", tt.child, tt.parent, got)
		}
	}
}
