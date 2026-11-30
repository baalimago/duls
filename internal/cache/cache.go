// Package cache keeps proven facts between runs: the count's line counts and
// phase 3's per-file facts, in one global store with one record per
// directory. A background writer appends them while the run works, and the
// run gives it a short tail after the answer. A cache problem is a miss: no
// call returns an error to the run (architecture/cache.md).
package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/measure"
	"github.com/baalimago/duls/internal/scan"
)

// The store's layout (architecture/cache.md).
const (
	// shardCount shards the store by directory: hash(directory) mod 256.
	shardCount = 256
	// shardCap is one shard's cap, 256 blocks of 4 KiB; the store's cap is
	// shardCount × shardCap = 256 MiB.
	shardCap = 1 << 20
	// shardLow is where eviction stops: 7/8 of the cap, 896 KiB, so one
	// eviction frees 128 KiB (32 blocks); 224 MiB for the store.
	shardLow = shardCap * 7 / 8
	// recordCap bounds one record, 16 blocks: a larger directory is split.
	recordCap = 64 << 10
	// batchCap bounds one append.
	batchCap = 64 << 10
	// queueCap bounds the facts waiting in memory, in encoded bytes; past it
	// a fact is not persisted, and the run keeps it.
	queueCap = 64 << 20
	// settleWindow is how old a witness must be before its fact is kept.
	settleWindow = 2 * time.Second
	// writeEvery is how often the writer drains the queue, and wakeAt the
	// queued bytes that wake it sooner: a directory's facts then mostly land
	// in one record per phase, not one per drain.
	writeEvery = time.Second
	wakeAt     = 1 << 20
	// fragmented is the records per directory above which an idle writer
	// compacts a shard, once per run: the count, phase 3 and the sums each
	// write their own records, and compaction folds them into one.
	fragmented = 2
	// touchEvery is the least age of a directory's last write or touch for
	// a reuse to touch it again: recency finer than an hour buys eviction
	// nothing, and every touch costs a record.
	touchEvery = time.Hour
	// slowWrite is an append slow enough to mean the disk is congested; the
	// writer then backs off, doubling up to backoffMax.
	slowWrite  = 20 * time.Millisecond
	backoffMax = 500 * time.Millisecond
)

// Config is one store's parameters. Now and After are the clock; nil is the
// wall clock.
type Config struct {
	Dir     string
	Root    string
	Refresh time.Duration
	Now     func() time.Time
	After   func(time.Duration) <-chan time.Time
}

// Store is the on-disk fact store.
type Store interface {
	measure.Measured
	inspect.Remembered

	// Finish gives the writer at most budget to append what is still queued,
	// then stops it, and returns by the end of the budget whatever the disk
	// does: what is not written is not cached. It is safe to call twice.
	Finish(budget time.Duration)

	// Close stops the writer without waiting for the queue, and waits at most
	// a second for it to finish the append it is in.
	Close()
}

// Open opens the store and starts its writer.
//
//   - An empty Dir, a Refresh at or below zero, or a Root inside Dir returns
//     a disabled Store and a nil error: every lookup misses and nothing is
//     written. A Dir inside Root keeps the store open, and the caller skips
//     that directory in its walk, so the run never reports the files it
//     writes. (Open.1, I10)
//   - Failure to create the store directory returns an error in the form
//     `cache: open <Dir>: <err>`; the caller treats it as cache-off. (Open.2)
//   - A damaged or torn record reads as a miss and ends its shard's log
//     there. (Open.4, I14)
func Open(c Config) (Store, error) {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.After == nil {
		c.After = time.After
	}
	s := &store{cfg: c, write: (*os.File).Write}
	if c.Dir == "" || c.Refresh <= 0 {
		s.off = true
		return s, nil
	}
	dir, err := filepath.Abs(c.Dir)
	if err != nil {
		return nil, fmt.Errorf("cache: open %s: %w", c.Dir, err)
	}
	if c.Root != "" {
		root, err := filepath.Abs(c.Root)
		if err != nil {
			return nil, fmt.Errorf("cache: open %s: %w", c.Dir, err)
		}
		if within(root, dir) {
			s.off = true
			return s, nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("cache: open %s: %w", c.Dir, err)
	}
	s.dir = dir
	s.start()
	return s, nil
}

type store struct {
	cfg    Config
	dir    string
	off    bool
	shards [shardCount]shard
	queue  queue
	// write appends to a shard's log; tests stand in a slow disk.
	write func(*os.File, []byte) (int, error)

	wake      chan struct{}
	stop      chan struct{}
	exited    chan struct{}
	drained   chan struct{}
	finishing atomic.Bool
	once      sync.Once
	drainOnce sync.Once
}

func (s *store) start() {
	for i := range s.shards {
		s.shards[i].path = shardPath(s.dir, i)
	}
	s.queue.dirs, s.queue.limit = map[string]*queuedDir{}, queueCap
	s.queue.touches, s.queue.touched, s.queue.written = map[string]time.Time{}, map[string]bool{}, map[string]bool{}
	s.wake = make(chan struct{}, 1)
	s.stop = make(chan struct{})
	s.exited = make(chan struct{})
	s.drained = make(chan struct{})
	go s.writer()
}

// LinesIn returns the line counts held for one directory.
func (s *store) LinesIn(dir string) measure.HeldLines {
	return s.heldIn(dir)
}

// FactsIn returns the per-file facts held for one directory.
func (s *store) FactsIn(dir string) inspect.HeldFacts {
	return s.heldIn(dir)
}

func (s *store) heldIn(dir string) held {
	h := held{now: s.cfg.Now(), refresh: s.cfg.Refresh}
	if s.off {
		return h
	}
	dir = filepath.Clean(dir)
	var last time.Time
	h.entries, last = s.shards[shardOf(dir)].held(dir, h.now)
	if len(h.entries) > 0 && h.now.Sub(last) >= touchEvery {
		var once sync.Once
		h.reused = func() { once.Do(func() { s.queue.touch(dir, h.now) }) }
	}
	return h
}

// held is one directory's entries as the store read them, judged by the
// trust window at the time of the lookup. The first fact reused touches the
// directory, when its last write or touch is touchEvery old, so its recency
// survives the process.
type held struct {
	entries map[string]*entry
	now     time.Time
	refresh time.Duration
	reused  func()
}

func (h held) fresh(name string, w scan.Witness) (*entry, bool) {
	e := h.entries[name]
	if e == nil || !sameWitness(e.w, w) || h.now.Sub(e.at) >= h.refresh {
		return nil, false
	}
	if h.reused != nil {
		h.reused()
	}
	return e, true
}

func (h held) Lines(name string, w scan.Witness) (int64, bool) {
	e, ok := h.fresh(name, w)
	if !ok || !e.hasLines {
		return 0, false
	}
	return e.lines, true
}

func (h held) File(name string, w scan.Witness) (inspect.FileFacts, bool) {
	e, ok := h.fresh(name, w)
	if !ok || (!e.facts.Read && !e.facts.Hashed) {
		return inspect.FileFacts{}, false
	}
	return e.facts, true
}

// StoreFact offers one proven line count to the writer's queue.
func (s *store) StoreFact(f measure.Fact) {
	s.offer(f.Path, &entry{w: f.W, lines: f.Lines, hasLines: true})
}

// StoreFile offers one file's proven facts to the writer's queue.
func (s *store) StoreFile(f inspect.FileFact) {
	s.offer(f.Path, &entry{w: f.W, facts: f.Facts})
}

func (s *store) offer(path string, e *entry) {
	now := s.cfg.Now()
	if s.off || !settled(now, e.w) {
		return
	}
	e.at = now
	path = filepath.Clean(path)
	if s.queue.add(filepath.Dir(path), filepath.Base(path), e) {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// Finish gives the writer at most budget to drain the queue, then stops it.
func (s *store) Finish(budget time.Duration) {
	if s.off {
		return
	}
	s.once.Do(func() {
		deadline := s.cfg.After(budget)
		s.finishing.Store(true)
		select {
		case s.wake <- struct{}{}:
		default:
		}
		spent := false
		select {
		case <-s.drained:
		case <-deadline:
			spent = true
		}
		s.queue.close()
		close(s.stop)
		// A timer's channel delivers once: a budget already spent returns at
		// once, rather than wait on it again for a writer stuck in an append.
		if spent {
			return
		}
		select {
		case <-s.exited:
		case <-deadline:
		}
	})
}

// Close stops the writer without waiting for the queue, and waits at most a
// second for it to finish the append it is in.
func (s *store) Close() {
	if s.off {
		return
	}
	s.once.Do(func() {
		s.queue.close()
		close(s.stop)
		select {
		case <-s.exited:
		case <-s.cfg.After(time.Second):
		}
	})
}

// Inside reports whether child lies inside parent, or is parent itself.
func Inside(child, parent string) bool {
	return within(child, parent)
}

func within(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func settled(now time.Time, w scan.Witness) bool {
	newest := w.Mod
	if w.Change.After(newest) {
		newest = w.Change
	}
	return !newest.IsZero() && now.Sub(newest) >= settleWindow
}
