package cache

import (
	"slices"
	"sync"
	"time"
)

// queue holds the facts offered and not yet appended, by directory, under
// queueCap encoded bytes. Past the cap an offer is not persisted.
type queue struct {
	mu      sync.Mutex
	dirs    map[string]*queuedDir
	bytes   int
	limit   int
	dropped int
	closed  bool
	// touches are the directories this run reused, by the time of the
	// reuse; touched and written remember, for the whole run, every
	// directory touched and every directory given facts, so a directory gets
	// at most one touch a run and none when it was written.
	touches map[string]time.Time
	touched map[string]bool
	written map[string]bool
}

// queuedDir is one directory's queued entries and the time of the oldest,
// which its records carry, so the trust window starts at the first proof.
type queuedDir struct {
	entries map[string]*entry
	oldest  time.Time
}

// add queues one entry and reports whether the queue holds a batch.
func (q *queue) add(dir, name string, e *entry) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	q.written[dir] = true
	delete(q.touches, dir)
	d := q.dirs[dir]
	if d == nil {
		d = &queuedDir{entries: map[string]*entry{}, oldest: e.at}
		q.dirs[dir] = d
	}
	if held := d.entries[name]; held != nil {
		held.merge(e)
		return false
	}
	size := e.size(name)
	if q.bytes+size > q.limit {
		q.dropped++
		return false
	}
	d.entries[name] = e
	q.bytes += size
	return q.bytes >= wakeAt
}

// touch queues a touch of a reused directory, unless this run touched it
// already or gave it facts.
func (q *queue) touch(dir string, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.touched[dir] || q.written[dir] {
		return
	}
	q.touched[dir] = true
	q.touches[dir] = at
}

// take empties the queue: the facts by directory, and the touches.
func (q *queue) take() (map[string]*queuedDir, map[string]time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.dirs) == 0 && len(q.touches) == 0 {
		return nil, nil
	}
	dirs, touches := q.dirs, q.touches
	q.dirs, q.touches, q.bytes = map[string]*queuedDir{}, map[string]time.Time{}, 0
	return dirs, touches
}

// waiting reports whether a fact or a touch is queued.
func (q *queue) waiting() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.dirs) > 0 || len(q.touches) > 0
}

func (q *queue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
}

// writer appends the queue to the shards while the run works: every
// writeEvery, or at once when a batch is queued. A slow append means the disk
// is congested, so the writer backs off and lets the scan have it; the queue
// waits in memory. Between batches it compacts a shard over its cap, never
// in the tail. It exits on stop.
func (s *store) writer() {
	defer close(s.exited)
	lowerPriority()
	tick := time.NewTicker(writeEvery)
	defer tick.Stop()
	var backoff time.Duration
	for {
		select {
		case <-s.stop:
			return
		case <-s.wake:
		case <-tick.C:
		}
		if !s.drain(&backoff) {
			return
		}
		if s.finishing.Load() {
			s.drainOnce.Do(func() { close(s.drained) })
			continue
		}
		s.compactIdle()
	}
}

// drain appends everything queued, shard by shard, in batches of at most
// batchCap, and reports false when the store stopped meanwhile. A batch that
// would take its shard past its cap first compacts the shard; in the tail,
// which never compacts, the batch is skipped and its facts are not cached. So
// no shard exceeds its cap by more than one batch.
func (s *store) drain(backoff *time.Duration) bool {
	for {
		dirs, touches := s.queue.take()
		if dirs == nil && touches == nil {
			return true
		}
		batches := map[int][]byte{}
		for _, dir := range sortedKeys(dirs) {
			d := dirs[dir]
			for _, e := range d.entries {
				e.at = d.oldest
			}
			idx := shardOf(dir)
			batches[idx] = append(batches[idx], encodeDir(dir, d.entries)...)
		}
		for _, dir := range sortedKeys(touches) {
			idx := shardOf(dir)
			batches[idx] = append(batches[idx], encodeTouch(dir, touches[dir])...)
		}
		for idx := range shardCount {
			sh := &s.shards[idx]
			for frames := batches[idx]; len(frames) > 0; {
				chunk := cut(frames, batchCap)
				frames = frames[len(chunk):]
				if !sh.fits(len(chunk)) {
					if s.finishing.Load() {
						continue
					}
					// A failed compaction keeps the log as it was.
					_ = sh.compact(shardLow, s.dir, s.cfg.Now(), s.cfg.Refresh)
				}
				start := time.Now()
				// A failed append is a miss: its facts are not cached.
				_ = sh.appendFrames(chunk, s.write)
				if s.stopped() || !s.pause(time.Since(start), backoff) {
					return false
				}
			}
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func (s *store) stopped() bool {
	select {
	case <-s.stop:
		return true
	default:
		return false
	}
}

// pause backs off after a slow append, unless the run is in its tail, and
// reports false when the store stopped meanwhile.
func (s *store) pause(took time.Duration, backoff *time.Duration) bool {
	if took < slowWrite || s.finishing.Load() {
		*backoff = 0
		return true
	}
	*backoff = min(max(2**backoff, slowWrite), backoffMax)
	select {
	case <-s.stop:
		return false
	case <-time.After(*backoff):
		return true
	}
}

// compactIdle compacts, while nothing is queued, every shard that is due:
// over its cap, holding a record older than the trust window, or holding
// more than fragmented records per directory. Each shard is compacted at most
// once per run, at the writer's low priority, whether or not the run had
// anything to write, so a store left over its cap by an older binary or a
// crash heals. It stops as soon as a fact is queued: the scan's facts go
// first.
func (s *store) compactIdle() {
	for i := range s.shards {
		if s.finishing.Load() || s.stopped() || s.queue.waiting() {
			return
		}
		sh := &s.shards[i]
		if now := s.cfg.Now(); sh.due(now, s.cfg.Refresh) {
			// A failed compaction keeps the log as it was.
			_ = sh.compact(shardLow, s.dir, now, s.cfg.Refresh)
		}
	}
}

// cut is the longest prefix of whole frames within limit, and at least one.
func cut(frames []byte, limit int) []byte {
	end := 0
	for end < len(frames) {
		n := frameHead + int(uint32(frames[end])|uint32(frames[end+1])<<8|uint32(frames[end+2])<<16|uint32(frames[end+3])<<24)
		if end > 0 && end+n > limit {
			break
		}
		end += n
	}
	return frames[:end]
}
