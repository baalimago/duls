// Package measure counts the lines of admitted files in a fixed order, with a
// bounded pool, under the run's deadline, publishing a fact only when the
// file's witness survived the read.
package measure

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

// Plan is the dispatch input: the walk's directories, in DirSeq order.
type Plan struct {
	Root string
	Dirs []scan.Dir
}

// Measured is the store seam the count consumes; internal/cache implements it
// (architecture/cache.md).
type Measured interface {
	// LinesIn returns the line counts the store holds for one directory, by
	// its absolute path; the count asks once per directory it lists.
	LinesIn(dir string) HeldLines

	// StoreFact offers one proven fact to the store.
	//
	//   - It never blocks the count and never fails: a store that cannot keep
	//     up drops the persistence of the fact, never the fact, which costs a
	//     future re-read and nothing else. (StoreFact.1)
	//   - It does not persist a fact until its witness is older than the settle
	//     window. (StoreFact.2, I25)
	StoreFact(f Fact)
}

// HeldLines is what the store holds for one directory.
type HeldLines interface {
	// Lines returns the line count stored for one file of the directory with
	// this witness.
	//
	//   - It reports false on any witness difference and never returns an error.
	//     (FileLines.1)
	//   - It reports false for a fact outside the configured trust window; a
	//     damaged store reads as a miss. (FileLines.2)
	//   - A returned count follows the LF rule. (FileLines.3, I7)
	Lines(name string, w scan.Witness) (int64, bool)
}

// Fact is one proven line count.
type Fact struct {
	Path  string
	Lines int64
	W     scan.Witness
}

// Options are the count's parameters.
type Options struct {
	Workers int
	Chunk   int
	Large   int64
	All     bool
	Types   bool
	Exclude scan.Exclude
	Now     func() time.Time
	Open    func(string) (*os.File, error)
	Store   Measured
	Sink    scan.Sink
}

// Result is what one count proved. Roles splits Measured, Lines and Skipped by
// each file's role (architecture/role.md). ChangedDirs counts the directories
// that changed since the walk, whose walk-counted files are Unknown; IOErrors
// counts the files skipped for an I/O error (EIO), Unknown too.
type Result struct {
	Lines       int64
	Measured    int
	Skipped     int
	Unknown     int
	Unreadable  int
	Reused      int
	ChangedDirs int
	IOErrors    int
	Named       map[string]int64
	Roles       [role.Count]role.Tally
	Stopped     scan.Stop
}

// Counter counts lines under a deadline.
type Counter interface {
	// Count walks the plan's directories and counts the admitted files.
	//
	//   - Directories are visited in plan.Dirs order; inside one directory the
	//     admitted files are dispatched by size descending then name, one file
	//     per free worker, and no file is dispatched twice. At dispatch, Count
	//     takes its own path witness; it does not use a per-file witness from the
	//     walk. Worker interleaving does not change the completed measured set.
	//     (Count.1, I17, I22)
	//   - An admitted file is a regular file whose final extension is not on the
	//     deny-list; an extensionless file is admitted. Options.Types admits
	//     every regular file. Hidden entries follow Options.All, and a file
	//     Options.Exclude matches is left out before the deny-list, as the walk
	//     left it out (architecture/scan.md). A denied file is Skipped, never
	//     opened. (Count.2, I8)
	//   - A file whose size is at least Options.Large, when Large is above zero,
	//     is Skipped without being opened. (Count.3)
	//   - A file is read in Chunk-sized pieces over one buffer per worker, and
	//     lines follow the LF rule. Count is the content-reading phase; the walk
	//     does not open regular files. (Count.4, I7, I16)
	//   - A fact exists only when the dispatch witness, pre-read and post-read
	//     descriptor witnesses, and the path witness after close agree, the read
	//     reached EOF, and the count does not exceed the file's size; anything else
	//     is Unknown and is not stored. (Count.5, I3, I25)
	//   - A store hit with a matching witness is Measured without opening the
	//     file; the coordinator is the only caller of StoreFact. (Count.6)
	//   - An open refused for permission is Unknown and Unreadable, not an
	//     error. A path that vanished or no longer names a regular file
	//     (scan.OpenRegular) is Unknown: it is never read or waited on. An open,
	//     stat, read or close that fails with EIO (a failing disk) is Unknown
	//     and counted in IOErrors. Any other read or close failure returns a
	//     wrapped error and no Result; a failed witness is Unknown and is not
	//     stored. (Count.7, I24)
	//   - Each directory is listed again through the root with scan.Relist. A
	//     directory that is no longer the one the walk listed (gone, refused,
	//     swapped, or changed by its witness) is counted in ChangedDirs and the
	//     files the walk counted directly in it are Unknown; an entry that
	//     vanished between the listing and its stat is Unknown too. Neither is
	//     an error (architecture/measure.md).
	//   - Any end of ctx returns the whole facts held with Stopped set to
	//     scan.StopOf(ctx) and a nil error: a spent deadline and an interrupt
	//     are both a cut. (Count.8, I11)
	//   - Measured + Skipped + Unknown equals the number of files dispatched, and
	//     Unreadable is counted inside Unknown. (Count.9, I23)
	//   - Every goroutine it started has exited before it returns. (Count.10, I19)
	//   - Named holds the line count of every measured file that is one of its
	//     directory's six largest children, keyed by root-relative path. (Count.11)
	//   - Roles holds, per role of the root-relative path, the measured files,
	//     their lines and the skipped files; they sum to Measured, Lines and
	//     Skipped. (architecture/role.md)
	//   - The first non-context failure cancels remaining workers and is
	//     returned. (Count.12, I20, D26)
	//   - Count publishes PhaseCount progress through opts.Sink with cumulative
	//     completed Files, measured Lines and completed Dirs counters, and Bytes
	//     held at the walk's byte total. (Count.13, D29)
	Count(ctx context.Context, plan Plan, opts Options) (Result, error)
}

// New returns the counter.
func New() Counter {
	return counter{}
}

const (
	defaultWorkers = 1
	defaultChunk   = 64 << 10
	publishEvery   = 100 * time.Millisecond
)

type counter struct{}

type job struct {
	path    string
	rel     string
	size    int64
	witness scan.Witness
	peer    bool
	role    role.Role
}

type outcome struct {
	job
	lines      int64
	measured   bool
	unknown    bool
	unreadable bool
	ioError    bool
	aborted    bool
	err        error
}

type candidate struct {
	job
	skipped    bool
	unknown    bool
	unreadable bool
}

func (counter) Count(parent context.Context, plan Plan, opts Options) (Result, error) {
	opts = withDefaults(opts)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	state := &state{opts: opts, named: map[string]int64{}, sink: opts.Sink, now: opts.Now}
	if len(plan.Dirs) > 0 {
		state.bytes = plan.Dirs[0].Bytes
	}
	own := ownFiles(plan.Dirs)
	// One read buffer per worker for the whole count, not one per file: a
	// buffer per file is the count's largest allocation and feeds the GC.
	buffers := make([][]byte, opts.Workers)
	var cut bool
	for _, dir := range plan.Dirs {
		if ctx.Err() != nil {
			cut = true
			break
		}
		listed := counter{}.list(plan.Root, dir, opts)
		if listed.skipped {
			state.changedDirs++
			state.unknown += own[dir.Path]
			state.dirs++
			state.tick(false)
			continue
		}
		candidates := listed.candidates
		held := state.held(filepath.Join(plan.Root, filepath.FromSlash(dir.Path)))
		var jobs []job
		for _, cand := range candidates {
			switch {
			case cand.unknown:
				state.unknown++
			case cand.skipped:
				state.skipped++
				state.roles[cand.role].Skipped++
			default:
				state.lookup(cand.job, held)
				if !state.hit {
					jobs = append(jobs, cand.job)
				}
			}
			state.tick(false)
		}
		outcomes, err := counter{}.run(ctx, jobs, opts, cancel, buffers)
		if err != nil {
			return Result{}, err
		}
		for _, out := range outcomes {
			if out.err != nil {
				return Result{}, out.err
			}
			state.apply(out)
		}
		state.dirs++
		state.tick(true)
		if ctx.Err() != nil {
			cut = true
			break
		}
	}
	stopped := scan.StopNone
	if cut {
		stopped = scan.StopOf(parent)
	}
	return Result{
		Lines:       state.lines,
		Measured:    state.measured,
		Skipped:     state.skipped,
		Unknown:     state.unknown,
		Unreadable:  state.unreadable,
		Reused:      state.reused,
		ChangedDirs: state.changedDirs,
		IOErrors:    state.ioErrors,
		Named:       state.named,
		Roles:       state.roles,
		Stopped:     stopped,
	}, nil
}

// ownFiles is, per directory, the files the walk counted directly in it: its
// subtree's files less its subdirectories'.
func ownFiles(dirs []scan.Dir) map[string]int {
	own := make(map[string]int, len(dirs))
	for _, d := range dirs {
		own[d.Path] += d.Files
		if d.Path != "" {
			own[parentOf(d.Path)] -= d.Files
		}
	}
	return own
}

func parentOf(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return ""
}

type state struct {
	opts        Options
	sink        scan.Sink
	now         func() time.Time
	named       map[string]int64
	bytes       int64
	lines       int64
	measured    int
	skipped     int
	unknown     int
	unreadable  int
	reused      int
	changedDirs int
	ioErrors    int
	roles       [role.Count]role.Tally
	dirs        int64
	hit         bool
	last        time.Time
}

// held is what the store holds for one directory, nil without a store.
func (s *state) held(dir string) HeldLines {
	if s.opts.Store == nil {
		return nil
	}
	return s.opts.Store.LinesIn(dir)
}

func (s *state) lookup(j job, held HeldLines) {
	s.hit = false
	if held == nil {
		return
	}
	lines, ok := held.Lines(filepath.Base(j.path), j.witness)
	if !ok {
		return
	}
	s.hit = true
	s.reused++
	s.prove(j, lines)
}

func (s *state) apply(out outcome) {
	switch {
	case out.unknown:
		s.unknown++
		if out.unreadable {
			s.unreadable++
		}
		if out.ioError {
			s.ioErrors++
		}
		if out.aborted {
			// The run was cut: the fact is not whole and not stored.
		}
	case out.measured:
		s.prove(out.job, out.lines)
		if s.opts.Store != nil {
			s.opts.Store.StoreFact(Fact{Path: out.path, Lines: out.lines, W: out.witness})
		}
	}
	s.tick(false)
}

func (s *state) prove(j job, lines int64) {
	s.measured++
	s.lines += lines
	s.roles[j.role].Files++
	s.roles[j.role].Lines += lines
	if j.peer {
		s.named[j.rel] = lines
	}
}

func (s *state) tick(force bool) {
	if s.sink == nil {
		return
	}
	now := s.now()
	if !force && now.Sub(s.last) < publishEvery {
		return
	}
	s.last = now
	s.sink.Publish(scan.Progress{
		Phase: scan.PhaseCount,
		Files: int64(s.measured + s.skipped + s.unknown),
		Bytes: s.bytes,
		Lines: s.lines,
		Dirs:  s.dirs,
	})
}

// listing is one directory's candidates in dispatch order, or that the
// directory changed since the walk and was skipped.
type listing struct {
	candidates []candidate
	skipped    bool
}

// list relists a directory of the walk through root and returns its
// candidates. An entry whose stat fails is Unknown when the directory said it
// was a regular file, Unreadable too when the stat was refused, and left out
// otherwise.
func (c counter) list(rootPath string, dir scan.Dir, opts Options) listing {
	entries, err := scan.Relist(rootPath, dir)
	if err != nil {
		return listing{skipped: true}
	}
	path := filepath.Join(rootPath, filepath.FromSlash(dir.Path))
	peek := make(map[string]bool, len(dir.Kids))
	for _, kid := range dir.Kids {
		if !kid.Dir {
			peek[kid.Name] = true
		}
	}
	var out []candidate
	for _, entry := range entries {
		name := entry.Name()
		if !opts.All && strings.HasPrefix(name, ".") {
			continue
		}
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		rel := join(dir.Path, name)
		abs := filepath.Join(path, name)
		if opts.Exclude.Match(filepath.ToSlash(abs)) == scan.Excluded {
			continue
		}
		cand := candidate{job: job{path: abs, rel: rel, peer: peek[name], role: role.Of(rel)}}
		if !opts.Types && denied(name) {
			cand.skipped = true
			out = append(out, cand)
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if entry.Type().IsRegular() {
				cand.unknown, cand.unreadable = true, errors.Is(err, fs.ErrPermission)
				out = append(out, cand)
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		cand.size = info.Size()
		cand.witness = scan.WitnessOf(info)
		if opts.Large > 0 && cand.size >= opts.Large {
			cand.skipped = true
		}
		out = append(out, cand)
	}
	slices.SortFunc(out, func(a, b candidate) int {
		if a.size != b.size {
			return compareDesc(a.size, b.size)
		}
		return strings.Compare(a.rel, b.rel)
	})
	return listing{candidates: out}
}

// run measures one directory's jobs on at most opts.Workers workers; worker i
// reads through buffers[i], allocated on first use and kept for the count.
func (c counter) run(ctx context.Context, jobs []job, opts Options, cancel context.CancelFunc, buffers [][]byte) ([]outcome, error) {
	if len(jobs) == 0 {
		return nil, nil
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	jobc := make(chan job)
	outc := make(chan outcome, len(jobs))
	var wg sync.WaitGroup
	workers := min(opts.Workers, len(jobs))
	for i := range workers {
		if buffers[i] == nil {
			buffers[i] = make([]byte, opts.Chunk)
		}
		buf := buffers[i]
		wg.Go(func() {
			for j := range jobc {
				out := c.measure(ctx, j, opts, buf)
				if out.err != nil {
					cancel()
				}
				outc <- out
			}
		})
	}
	go func() {
		defer close(jobc)
		for _, j := range jobs {
			select {
			case jobc <- j:
			case <-ctx.Done():
				return
			}
		}
	}()
	wg.Wait()
	close(outc)
	var out []outcome
	for o := range outc {
		out = append(out, o)
	}
	return out, nil
}

func (c counter) measure(ctx context.Context, j job, opts Options, buf []byte) outcome {
	out := outcome{job: j}
	file, err := opts.Open(j.path)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrPermission):
			out.unknown, out.unreadable = true, true
		case errors.Is(err, scan.ErrNotRegular) || errors.Is(err, fs.ErrNotExist):
			// Swapped or gone since the walk: missed, as a failed witness is.
			out.unknown = true
		default:
			out.fail(fmt.Errorf("measure: open %s: %w", j.path, err))
		}
		return out
	}
	pre, err := file.Stat()
	if err != nil {
		_ = file.Close()
		out.fail(fmt.Errorf("measure: stat %s: %w", j.path, err))
		return out
	}
	if scan.WitnessOf(pre) != j.witness {
		_ = file.Close()
		out.unknown = true
		return out
	}
	lines, err := countLines(ctx, file, buf)
	if errors.Is(err, errAborted) {
		_ = file.Close()
		out.unknown, out.aborted = true, true
		return out
	}
	if err != nil {
		_ = file.Close()
		out.fail(fmt.Errorf("measure: read %s: %w", j.path, err))
		return out
	}
	post, err := file.Stat()
	if err != nil {
		_ = file.Close()
		out.fail(fmt.Errorf("measure: stat %s: %w", j.path, err))
		return out
	}
	if scan.WitnessOf(post) != j.witness {
		_ = file.Close()
		out.unknown = true
		return out
	}
	if err := file.Close(); err != nil {
		out.fail(fmt.Errorf("measure: close %s: %w", j.path, err))
		return out
	}
	after, err := os.Lstat(j.path)
	if err != nil || scan.WitnessOf(after) != j.witness {
		out.unknown = true
		return out
	}
	if lines > j.size {
		out.unknown = true
		return out
	}
	out.measured = true
	out.lines = lines
	return out
}

// fail records why a file could not be measured: an I/O error (EIO, a failing
// disk) makes it Unknown and counted, and any other failure is the count's
// error.
func (o *outcome) fail(err error) {
	if errors.Is(err, syscall.EIO) {
		o.unknown, o.ioError = true, true
		return
	}
	o.err = err
}

var errAborted = errors.New("count aborted")

// newline is the searched byte; bytes.Count hands one-byte needles to the
// runtime's vector count, which beats a byte loop by an order of magnitude.
var newline = []byte{'\n'}

type lineCounter struct {
	newlines int64
	last     byte
	size     int64
}

func (c *lineCounter) add(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	c.size += int64(len(chunk))
	c.newlines += int64(bytes.Count(chunk, newline))
	c.last = chunk[len(chunk)-1]
}

func (c *lineCounter) lines() int64 {
	if c.size == 0 {
		return 0
	}
	if c.last == '\n' {
		return c.newlines
	}
	return c.newlines + 1
}

func countLines(ctx context.Context, file *os.File, buf []byte) (int64, error) {
	var counter lineCounter
	for {
		if ctx.Err() != nil {
			return 0, errAborted
		}
		n, err := file.Read(buf)
		if n > 0 {
			counter.add(buf[:n])
		}
		switch {
		case errors.Is(err, io.EOF):
			return counter.lines(), nil
		case err != nil:
			return 0, err
		}
	}
}

var deniedExtensions = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "bmp": true, "tif": true, "tiff": true,
	"webp": true, "ico": true, "heic": true, "heif": true, "avif": true, "psd": true,
	"zip": true, "tar": true, "gz": true, "tgz": true, "bz2": true, "tbz2": true, "xz": true,
	"txz": true, "zst": true, "7z": true, "rar": true, "lz4": true, "cab": true, "iso": true,
	"mp3": true, "mp4": true, "m4a": true, "m4v": true, "wav": true, "flac": true, "ogg": true,
	"ogv": true, "webm": true, "avi": true, "mkv": true, "mov": true, "wmv": true, "aac": true,
	"opus": true, "wma": true, "mpg": true, "mpeg": true, "flv": true,
	"o": true, "a": true, "so": true, "dylib": true, "obj": true, "pyc": true, "pyo": true,
	"class": true, "wasm": true, "lib": true, "pdb": true,
	"exe": true, "dll": true, "com": true, "msi": true, "app": true, "elf": true,
	"pdf": true, "doc": true, "docx": true, "odt": true, "ods": true, "odp": true, "epub": true,
	"xls": true, "xlsx": true, "ppt": true, "pptx": true,
}

func denied(name string) bool {
	ext := filepath.Ext(name)
	if ext == "" {
		return false
	}
	return deniedExtensions[strings.ToLower(ext[1:])]
}

func withDefaults(opts Options) Options {
	if opts.Workers < 1 {
		opts.Workers = defaultWorkers
	}
	if opts.Chunk < 1 {
		opts.Chunk = defaultChunk
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Open == nil {
		opts.Open = scan.OpenRegular
	}
	return opts
}

func compareDesc(a, b int64) int {
	switch {
	case a > b:
		return -1
	case a < b:
		return 1
	default:
		return 0
	}
}

func join(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}
