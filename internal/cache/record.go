package cache

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"time"

	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/scan"
)

// A shard is a log of framed records (architecture/cache.md):
//
//	frame:  u32 body length | u32 CRC-32C of the body | body
//	body:   version | written (varint ns) | directory | entry count | entries
//	entry:  name | dev | ino | size | mtime ns | ctime-mtime ns | flags | facts
//
// A record holds one directory's entries, at most recordCap bytes; a larger
// directory is split over several records. A frame whose length runs past the
// file or whose checksum fails ends the log there: a torn tail is ignored.
const (
	frameHead     = 8
	recordVersion = 1
)

// An entry's flags name the facts it carries.
const (
	hasLines byte = 1 << iota
	hasRead
	hasSum
)

// A read entry's flags name the facts reading proved.
const (
	readDecoded byte = 1 << iota
	readZipped
	readProse
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

var errShortData = errors.New("cache: short data")

// entry is what the store holds for one file: its witness and, each with the
// time it was written, its line count, what reading it proved, and its sum.
type entry struct {
	w        scan.Witness
	at       time.Time
	lines    int64
	hasLines bool
	facts    inspect.FileFacts
}

// merge folds a newer entry for the same file into e: the same witness keeps
// every fact either holds, the newer winning; a different witness is another
// version of the file, and only the newer entry's facts are true of it.
func (e *entry) merge(newer *entry) {
	if !sameWitness(e.w, newer.w) {
		*e = *newer
		return
	}
	if newer.at.After(e.at) {
		e.at = newer.at
	}
	if newer.hasLines {
		e.lines, e.hasLines = newer.lines, true
	}
	if newer.facts.Read {
		sum, hashed := e.facts.Sum, e.facts.Hashed
		e.facts = newer.facts
		if !newer.facts.Hashed {
			e.facts.Sum, e.facts.Hashed = sum, hashed
		}
	}
	if newer.facts.Hashed {
		e.facts.Sum, e.facts.Hashed = newer.facts.Sum, true
	}
}

// size estimates an entry's encoded bytes, for the queue's bound.
func (e *entry) size(name string) int {
	n := len(name) + 40
	if e.facts.Read {
		n += 8
		for _, link := range e.facts.Links {
			n += len(link) + 2
		}
	}
	if e.facts.Hashed {
		n += 32
	}
	return n
}

// encodeRecords frames one directory's entries written at one time, splitting
// them so that no frame exceeds recordCap.
func encodeRecords(dir string, written time.Time, names []string, entries map[string]*entry) []byte {
	var out []byte
	head := func() []byte {
		var b []byte
		b = append(b, recordVersion)
		b = binary.AppendVarint(b, written.UnixNano())
		return appendString(b, dir)
	}
	var body []byte
	count := 0
	flush := func() {
		if count == 0 {
			return
		}
		record := binary.AppendUvarint(head(), uint64(count))
		record = append(record, body...)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(record)))
		out = binary.LittleEndian.AppendUint32(out, crc32.Checksum(record, crcTable))
		out = append(out, record...)
		body, count = body[:0], 0
	}
	// A record is its head, the entry count and the entries; no record may
	// pass recordCap, which the reader takes for a torn tail
	// (architecture/cache.md).
	room := recordCap - len(head()) - binary.MaxVarintLen64
	for _, name := range names {
		item := appendEntry(nil, name, entries[name])
		if len(item) > room {
			// A note whose links alone pass the cap keeps its line count and
			// sum and loses what reading it proved, a miss; an entry still
			// too large is not stored.
			lean := *entries[name]
			lean.facts.Read = false
			if item = appendEntry(nil, name, &lean); len(item) > room {
				continue
			}
		}
		if count > 0 && len(body)+len(item) > room {
			flush()
		}
		body = append(body, item...)
		count++
	}
	flush()
	return out
}

// encodeTouch frames a touch: a record of the directory with no entry,
// whose time says the directory was reused then. It keeps a directory reused
// and never rewritten from looking old to eviction.
func encodeTouch(dir string, at time.Time) []byte {
	record := append([]byte{recordVersion}, binary.AppendVarint(nil, at.UnixNano())...)
	record = appendString(record, dir)
	record = binary.AppendUvarint(record, 0)
	out := binary.LittleEndian.AppendUint32(nil, uint32(len(record)))
	out = binary.LittleEndian.AppendUint32(out, crc32.Checksum(record, crcTable))
	return append(out, record...)
}

func appendEntry(b []byte, name string, e *entry) []byte {
	b = appendString(b, name)
	b = binary.AppendUvarint(b, e.w.Dev)
	b = binary.AppendUvarint(b, e.w.Ino)
	b = binary.AppendVarint(b, e.w.Size)
	b = binary.AppendVarint(b, e.w.Mod.UnixNano())
	b = binary.AppendVarint(b, e.w.Change.UnixNano()-e.w.Mod.UnixNano())
	var flags byte
	if e.hasLines {
		flags |= hasLines
	}
	if e.facts.Read {
		flags |= hasRead
	}
	if e.facts.Hashed {
		flags |= hasSum
	}
	b = append(b, flags)
	if e.hasLines {
		b = binary.AppendVarint(b, e.lines)
	}
	if e.facts.Read {
		f := e.facts
		var read byte
		if f.Decoded {
			read |= readDecoded
		}
		if f.Zipped {
			read |= readZipped
		}
		if f.Prose {
			read |= readProse
		}
		b = append(b, byte(f.Kind), read)
		if f.Decoded {
			b = binary.AppendUvarint(b, uint64(f.Pixels.Width))
			b = binary.AppendUvarint(b, uint64(f.Pixels.Height))
		}
		if f.Zipped {
			b = binary.AppendUvarint(b, uint64(f.Entries))
			b = binary.AppendVarint(b, f.Unpacked)
		}
		if f.Prose {
			b = binary.AppendVarint(b, f.Words)
			b = binary.AppendUvarint(b, uint64(f.Tasks))
			b = binary.AppendUvarint(b, uint64(len(f.Links)))
			for _, link := range f.Links {
				b = appendString(b, link)
			}
		}
	}
	if e.facts.Hashed {
		b = append(b, e.facts.Sum[:]...)
	}
	return b
}

// header is a record's directory and write time, read without its entries.
type header struct {
	dir     string
	written time.Time
}

func readHeader(body []byte) (header, *reader, bool) {
	r := &reader{buf: body}
	if r.byte() != recordVersion {
		return header{}, nil, false
	}
	h := header{written: time.Unix(0, r.varint())}
	h.dir = r.string()
	return h, r, r.err == nil
}

// decodeRecord folds a record body's entries into into.
func decodeRecord(body []byte, into map[string]*entry) bool {
	h, r, ok := readHeader(body)
	if !ok {
		return false
	}
	count := r.uvarint()
	for range count {
		if r.err != nil {
			return false
		}
		name, e := r.entry(h.written)
		if r.err != nil {
			return false
		}
		if held := into[name]; held != nil {
			held.merge(e)
		} else {
			into[name] = e
		}
	}
	return r.err == nil
}

func (r *reader) entry(written time.Time) (string, *entry) {
	name := r.string()
	e := &entry{at: written}
	e.w.Dev = r.uvarint()
	e.w.Ino = r.uvarint()
	e.w.Size = r.varint()
	mod := r.varint()
	e.w.Mod = time.Unix(0, mod)
	e.w.Change = time.Unix(0, mod+r.varint())
	flags := r.byte()
	if flags&hasLines != 0 {
		e.lines, e.hasLines = r.varint(), true
	}
	if flags&hasRead != 0 {
		f := &e.facts
		f.Read = true
		f.Kind = inspect.Kind(r.byte())
		read := r.byte()
		if read&readDecoded != 0 {
			f.Decoded = true
			f.Pixels.Width, f.Pixels.Height = int(r.uvarint()), int(r.uvarint())
		}
		if read&readZipped != 0 {
			f.Zipped = true
			f.Entries, f.Unpacked = int(r.uvarint()), r.varint()
		}
		if read&readProse != 0 {
			f.Prose = true
			f.Words, f.Tasks = r.varint(), int(r.uvarint())
			links := r.uvarint()
			if links > uint64(len(r.buf)) {
				r.err = errShortData
				return name, e
			}
			for range links {
				f.Links = append(f.Links, r.string())
			}
		}
	}
	if flags&hasSum != 0 {
		if len(r.buf) < len(e.facts.Sum) {
			r.err = errShortData
			return name, e
		}
		copy(e.facts.Sum[:], r.buf)
		r.buf = r.buf[len(e.facts.Sum):]
		e.facts.Hashed = true
	}
	return name, e
}

func appendString(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

type reader struct {
	buf []byte
	err error
}

func (r *reader) byte() byte {
	if r.err != nil || len(r.buf) < 1 {
		r.err = errShortData
		return 0
	}
	value := r.buf[0]
	r.buf = r.buf[1:]
	return value
}

func (r *reader) uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	value, n := binary.Uvarint(r.buf)
	if n <= 0 {
		r.err = errShortData
		return 0
	}
	r.buf = r.buf[n:]
	return value
}

func (r *reader) varint() int64 {
	if r.err != nil {
		return 0
	}
	value, n := binary.Varint(r.buf)
	if n <= 0 {
		r.err = errShortData
		return 0
	}
	r.buf = r.buf[n:]
	return value
}

func (r *reader) string() string {
	length := r.uvarint()
	if r.err != nil || length > uint64(len(r.buf)) {
		r.err = errShortData
		return ""
	}
	value := string(r.buf[:length])
	r.buf = r.buf[length:]
	return value
}

func sameWitness(a, b scan.Witness) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size &&
		a.Mod.Equal(b.Mod) && a.Change.Equal(b.Change)
}
