package cache

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// shard is one log file and what this process knows of it: where each
// directory's records lie, when each directory was last written or reused,
// and how much of the file is whole records.
type shard struct {
	mu     sync.Mutex
	path   string
	loaded bool
	file   *os.File
	valid  int64
	length int64
	dirs   map[string]*dirIndex
	// records counts the records indexed; compacted is set once this
	// process has compacted the shard.
	records   int
	compacted bool
}

// dirIndex is one directory's records in the log, newest last.
type dirIndex struct {
	spans []span
	last  time.Time
	bytes int64
}

// span is one record body: its offset in the log, its length, its checksum,
// checked again on every read, and the time it was written.
type span struct {
	off, n  int64
	sum     uint32
	written time.Time
}

// load indexes the log once: every whole record from the start, up to the
// first frame that runs past the file or fails its checksum.
func (sh *shard) load() {
	if sh.loaded {
		return
	}
	sh.loaded = true
	sh.dirs = map[string]*dirIndex{}
	sh.records = 0
	file, err := os.Open(sh.path)
	if err != nil {
		return
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return
	}
	sh.file, sh.length = file, info.Size()
	sh.valid = sh.index(bufio.NewReaderSize(io.NewSectionReader(file, 0, info.Size()), 64<<10), 0, info.Size())
}

// index registers the whole records read from r, which starts at offset base
// of a log of the given length, and returns the offset after the last one.
func (sh *shard) index(r io.Reader, base, length int64) int64 {
	head := make([]byte, frameHead)
	var body []byte
	off := base
	for {
		if _, err := io.ReadFull(r, head); err != nil {
			return off
		}
		n := int64(binary.LittleEndian.Uint32(head))
		sum := binary.LittleEndian.Uint32(head[4:])
		if n <= 0 || n > recordCap || off+frameHead+n > length {
			return off
		}
		body = slices.Grow(body[:0], int(n))[:n]
		if _, err := io.ReadFull(r, body); err != nil || crc32.Checksum(body, crcTable) != sum {
			return off
		}
		h, _, ok := readHeader(body)
		if !ok {
			return off
		}
		d := sh.dirs[h.dir]
		if d == nil {
			d = &dirIndex{}
			sh.dirs[h.dir] = d
		}
		d.spans = append(d.spans, span{off: off + frameHead, n: n, sum: sum, written: h.written})
		sh.records++
		d.bytes += frameHead + n
		if h.written.After(d.last) {
			d.last = h.written
		}
		off += frameHead + n
	}
}

// held reads one directory's records, oldest first, marks it used now, and
// returns when it was last written or touched before that. A record that no
// longer reads back whole ends the directory there.
func (sh *shard) held(dir string, now time.Time) (map[string]*entry, time.Time) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.load()
	d := sh.dirs[dir]
	if d == nil || sh.file == nil {
		return nil, time.Time{}
	}
	last := d.last
	if now.After(d.last) {
		d.last = now
	}
	out := map[string]*entry{}
	for _, sp := range d.spans {
		body := make([]byte, sp.n)
		if _, err := sh.file.ReadAt(body, sp.off); err != nil || crc32.Checksum(body, crcTable) != sp.sum {
			return out, last
		}
		if !decodeRecord(body, out) {
			return out, last
		}
	}
	return out, last
}

// appendFrames appends whole frames to the log in one write and indexes
// them. A torn tail is cut first, so the frames are reachable.
func (sh *shard) appendFrames(frames []byte, write func(*os.File, []byte) (int, error)) error {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.load()
	if sh.length > sh.valid {
		if err := os.Truncate(sh.path, sh.valid); err != nil {
			return err
		}
		sh.length = sh.valid
	}
	file, err := os.OpenFile(sh.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := write(file, frames); err != nil {
		_ = file.Close()
		return err
	}
	end, err := file.Seek(0, io.SeekCurrent)
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if sh.file == nil {
		if sh.file, err = os.Open(sh.path); err != nil {
			sh.file = nil
			return err
		}
	}
	start := end - int64(len(frames))
	sh.valid = sh.index(bytes.NewReader(frames), start, end)
	sh.length = end
	return nil
}

// due reports whether the log needs a compaction: over its cap, holding a
// record older than the trust window, or holding more than fragmented
// records per directory.
func (sh *shard) due(now time.Time, refresh time.Duration) bool {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.load()
	if sh.compacted || sh.file == nil {
		return false
	}
	if sh.length > shardCap || sh.records > fragmented*len(sh.dirs) {
		return true
	}
	for _, d := range sh.dirs {
		for _, sp := range d.spans {
			if now.Sub(sp.written) >= refresh {
				return true
			}
		}
	}
	return false
}

// fits reports whether n more bytes keep the log within its cap.
func (sh *shard) fits(n int) bool {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.load()
	return sh.length+int64(n) <= shardCap
}

// compact rewrites the log with one set of records per directory, its
// entries merged: first every fact older than the trust window is dropped,
// expired records being dead weight, then the least recently used
// directories, until the log fits under low. A directory's recency is the
// newest of its writes and touches, kept by one touch record
// (architecture/cache.md). It runs on the writer, never in the tail.
func (sh *shard) compact(low int64, tempDir string, now time.Time, refresh time.Duration) error {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.load()
	if sh.file == nil {
		return nil
	}
	type held struct {
		dir     string
		last    time.Time
		entries map[string]*entry
	}
	var dirs []held
	for dir, d := range sh.dirs {
		entries := map[string]*entry{}
		for _, sp := range d.spans {
			body := make([]byte, sp.n)
			if _, err := sh.file.ReadAt(body, sp.off); err != nil || crc32.Checksum(body, crcTable) != sp.sum || !decodeRecord(body, entries) {
				break
			}
		}
		for name, e := range entries {
			if now.Sub(e.at) >= refresh {
				delete(entries, name)
			}
		}
		if len(entries) > 0 {
			dirs = append(dirs, held{dir: dir, last: d.last, entries: entries})
		}
	}
	slices.SortFunc(dirs, func(a, b held) int {
		if c := b.last.Compare(a.last); c != 0 {
			return c
		}
		return strings.Compare(a.dir, b.dir)
	})
	var out []byte
	for _, d := range dirs {
		frames := encodeDir(d.dir, d.entries)
		if written := oldest(d.entries); d.last.After(written) {
			frames = append(frames, encodeTouch(d.dir, d.last)...)
		}
		if int64(len(out)+len(frames)) > low {
			break
		}
		out = append(out, frames...)
	}
	temp, err := os.CreateTemp(tempDir, "log-tmp-")
	if err != nil {
		return err
	}
	name := temp.Name()
	_, err = temp.Write(out)
	if cerr := temp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, sh.path)
	}
	if err != nil {
		_ = os.Remove(name)
		return err
	}
	_ = sh.file.Close()
	sh.file, sh.loaded, sh.compacted = nil, false, true
	sh.load()
	return nil
}

// encodeDir frames one directory's entries as one set of records, written at
// the time of its oldest entry: a fact may then expire sooner, never later.
func encodeDir(dir string, entries map[string]*entry) []byte {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	slices.Sort(names)
	return encodeRecords(dir, oldest(entries), names, entries)
}

// oldest is the earliest time among entries.
func oldest(entries map[string]*entry) time.Time {
	var at time.Time
	for _, e := range entries {
		if at.IsZero() || e.at.Before(at) {
			at = e.at
		}
	}
	return at
}

// shardOf is the shard that holds a directory: its path's CRC-32C modulo the
// shard count, so directories spread evenly and eviction stays in one shard.
func shardOf(dir string) int {
	return int(crc32.Checksum([]byte(dir), crcTable) % shardCount)
}

// shardPath names a shard's log, `log-NNN.log`. The store shares duls/v1
// with release v0.1.1, whose `shard-NNN.bin` and `tmp-*` files it never
// names, and whose pruning of every `shard-*` file never names its own
// (architecture/cache.md).
func shardPath(dir string, idx int) string {
	return filepath.Join(dir, "log-"+threeDigits(idx)+".log")
}

func threeDigits(n int) string {
	return string([]byte{byte('0' + n/100%10), byte('0' + n/10%10), byte('0' + n%10)})
}
