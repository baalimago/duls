// Package inspect is phase 3: a pass after the count that reads file content
// and states measured facts only. It sniffs each file's kind, reads the
// kind's facts from headers where the format allows, counts the words and
// links of text, and finds exact duplicates (architecture/inspect.md).
package inspect

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

// Plan is the pass's input: the walk's directories, in DirSeq order.
type Plan struct {
	Root string
	Dirs []scan.Dir
}

// Options are the pass's parameters. All and Exclude are the walk's, so the
// pass lists exactly the files the walk counted. Large, when above zero, is
// the size from which a text file is not read whole and a colliding file is
// not hashed.
type Options struct {
	Workers int
	Large   int64
	All     bool
	Exclude scan.Exclude
	Now     func() time.Time
	Open    func(string) (*os.File, error)
	Sink    Sink
	// Store holds the facts of earlier runs and keeps this run's; nil runs
	// without one (architecture/cache.md).
	Store Remembered
}

// Remembered is the store seam the pass consumes; internal/cache implements
// it.
type Remembered interface {
	// FactsIn returns the per-file facts the store holds for one directory,
	// by its absolute path; the pass asks once per directory it lists.
	FactsIn(dir string) HeldFacts
	// StoreFile offers one file's proven facts. It never blocks the pass and
	// never fails, and it keeps nothing whose witness is younger than the
	// settle window.
	StoreFile(f FileFact)
}

// HeldFacts is what the store holds for one directory.
type HeldFacts interface {
	// File returns the facts stored for one file of the directory with this
	// witness, within the trust window; false otherwise.
	File(name string, w scan.Witness) (FileFacts, bool)
}

// FileFact is one file's proven facts, by its absolute path and witness.
type FileFact struct {
	Path  string
	W     scan.Witness
	Facts FileFacts
}

// FileFacts are what reading one file proved. Read is set when the kind and
// its facts are known; Words, Tasks and Links (relative link destinations as
// written, resolved again on reuse) when the text was read whole; Hashed
// when Sum is the content's sha256. Kind is the sniffed kind; Text and Code
// follow the role of the path in the run that reuses them.
type FileFacts struct {
	Read     bool
	Kind     Kind
	Decoded  bool
	Pixels   Dimensions
	Zipped   bool
	Entries  int
	Unpacked int64
	Prose    bool
	Words    int64
	Tasks    int
	Links    []string
	Hashed   bool
	Sum      [32]byte
}

// Sink receives the pass's progress (architecture/inspect.md).
type Sink interface {
	// Publish records one observation.
	//
	//   - Files, Bytes and Hashed are cumulative and never lower than in the
	//     previous observation.
	//   - Facts returns the facts held at that moment, declared cut, from the
	//     same derivation as the result, so every observation is a correct
	//     partial view.
	//   - Publish runs on the orchestrator and must not block.
	Publish(p Progress)
}

// Progress is one observation of the pass. Files and Bytes count the
// inspected files and their bytes; Hashed counts the summed files.
type Progress struct {
	Files  int64
	Bytes  int64
	Hashed int64
	Facts  func() Result
}

// Result is what one pass proved. Inspected and Bytes count the files whose
// kind was read and their bytes; they equal the sums over Kinds.
//
// Unreadable counts the files the pass could not stat, open or read, IOErrors
// those of them an I/O error (EIO, a failing disk) hid, kept apart and not in
// Unreadable, Vanished the files gone, swapped or changed since the listing, and
// SkippedDirs the directories it did not list because they are no longer the
// ones the walk listed. None of them is a failure; each makes the claims that
// need every file inexact.
//
// Files is every file the listing proved, by path: what the walk counted and
// the pass could list. It is for the producers that join the pass
// (architecture/activity.md) and never part of the document.
type Result struct {
	Files       []File
	Kinds       []KindFacts
	Duplicates  Duplicates
	Notes       []Note
	Inspected   int
	Bytes       int64
	Unreadable  int
	IOErrors    int
	Vanished    int
	SkippedDirs int
	Stopped     scan.Stop
}

// File is one listed file: its path below the root, its size, its mtime, its
// role, and for a Go test file the source file it names, "" otherwise.
type File struct {
	Rel    string
	Size   int64
	Mod    time.Time
	Role   role.Role
	Source string
}

// The bounds of a result: no tree makes it longer (architecture/inspect.md).
const (
	// KindExtensions is the most extensions a kind lists.
	KindExtensions = 6
	// NoteLocations is the most directories a note lists.
	NoteLocations = 6
	// DuplicateGroups is the most duplicate groups listed, by wasted bytes.
	DuplicateGroups = 8
	// GroupPaths is the most paths a duplicate group lists.
	GroupPaths = 6
	// DuplicatePlaces is the most directories the duplicates list.
	DuplicatePlaces = 6
)

// KindFacts are one kind's inspected files, their bytes, its largest
// extensions by file count and how many more it has, and the facts the kind
// reads. A section is nil for a kind that does not read it.
type KindFacts struct {
	Kind           Kind
	Files          int
	Bytes          int64
	Extensions     []Extension
	ExtensionsMore int
	Pixels         *Pixels
	Zip            *Zip
	Words          *Words
	Markdown       *Markdown
	Go             *Go
}

// Extension is one final extension, lowercased with its dot, or "" for none.
type Extension struct {
	Ext   string
	Files int
}

// Pixels are the dimensions read from image headers: the images decoded, and
// the smallest and largest by pixel count. Min and Max hold no value while
// Decoded is zero.
type Pixels struct {
	Decoded int
	Min     Dimensions
	Max     Dimensions
}

// Dimensions are an image's width and height in pixels.
type Dimensions struct {
	Width  int
	Height int
}

// Zip is what the central directories of the decoded zip archives declare.
type Zip struct {
	Archives int
	Entries  int
	Unpacked int64
}

// Words counts the words of the text files read whole.
type Words struct {
	Files int
	Words int64
}

// Markdown is what the notes read whole hold. Links counts the relative links
// inside the root; Broken and Unchecked are part of them. Unlinked is -1
// until the pass has read every note, because it can only shrink as more
// notes are read.
type Markdown struct {
	Files     int
	Links     int
	Broken    int
	Unchecked int
	Tasks     int
	Unlinked  int
}

// Go counts the go.mod files, the packages (directories holding an inspected
// Go source file), the packages without a test file, the Go source files, and
// the source files a test file of their directory names.
type Go struct {
	Modules  int
	Packages int
	Untested int
	Files    int
	Paired   int
}

// Duplicates are the files whose whole content equals an earlier file's; the
// links of one inode are one file. Files counts the copies beyond the first of
// each group, Bytes the bytes they waste, and Where splits both by directory.
// Exact is false when the pass was cut, a directory or a file could not be
// listed, or a file of a colliding size was not summed; Unhashed counts those
// files. Groups and Where list the largest, and the More counts the rest.
type Duplicates struct {
	Files      int
	Bytes      int64
	Exact      bool
	Unhashed   int
	Groups     []Group
	GroupsMore int
	Where      []Place
	WhereMore  int
}

// Group is one set of equal files: the size of one, its sha256 in hex, and
// the first paths in order, the original first; More counts the rest.
type Group struct {
	Size  int64
	Sum   string
	Paths []string
	More  int
}

// Place is one directory's share of the copies.
type Place struct {
	Path  string
	Files int
	Bytes int64
}

// Unit is what a note's quantity counts.
type Unit uint8

const (
	UnitBytes Unit = iota
	UnitLinks
	UnitTasks
	UnitNotes
	UnitPackages
)

var unitNames = [...]string{"bytes", "links", "tasks", "notes", "packages"}

func (u Unit) String() string {
	if int(u) >= len(unitNames) {
		return "unit"
	}
	return unitNames[u]
}

// Note is one finding: the kind it concerns, or All, its quantity in its
// unit, what it is, and the directories with the largest part of it; More
// counts the directories not listed. With More at zero the locations' counts
// sum to the quantity.
type Note struct {
	Kind     Kind
	Quantity int64
	Unit     Unit
	What     string
	Where    []Location
	More     int
}

// Location is one directory and its part of a note's quantity. Path is
// slash-separated below the root, and "." is the root.
type Location struct {
	Path  string
	Count int64
}

// Inspector reads file content after the count.
type Inspector interface {
	// Inspect lists plan.Dirs again with the walk's filters and inspects every
	// regular file (architecture/inspect.md).
	//
	//   - One orchestrator owns the state: it lists, dispatches one job per
	//     free worker over an unbuffered channel in a fixed order, and folds
	//     each outcome whole. Hash jobs for colliding sizes follow the file
	//     jobs through the same workers.
	//   - The result is a function of the folded facts: at any worker count a
	//     finished pass states equal facts, and every list has a total order.
	//   - Any end of ctx, a spent deadline or an interrupt, stops dispatch at
	//     once, drops the outcomes in flight, and returns the facts folded so
	//     far with Stopped set to scan.StopOf(ctx).
	//   - A failure is a fact, never an error: a directory that is no longer
	//     the one the walk listed is skipped, and a file that is gone,
	//     swapped, refused or unreadable is counted and holds no fact.
	//   - It never reads a path outside plan.Root.
	//   - Every goroutine it started has exited before it returns.
	Inspect(ctx context.Context, plan Plan, opts Options) Result
}

// New returns the inspector.
func New() Inspector {
	return inspector{}
}

const (
	defaultWorkers = 1
	chunkSize      = 64 << 10
	publishEvery   = 100 * time.Millisecond
	// listAhead bounds the jobs listed and not yet dispatched.
	listAhead = 4096
)

type inspector struct{}

func (inspector) Inspect(ctx context.Context, plan Plan, opts Options) Result {
	opts = withDefaults(opts)
	pass, cancel := context.WithCancel(ctx)
	defer cancel()
	// Every listing and every link check goes through the root, so no path
	// leaves it; a root that cannot be opened skips every directory.
	root, err := os.OpenRoot(plan.Root)
	if err == nil {
		defer root.Close()
	}
	links := resolver(root)
	o := &orchestrator{opts: opts, state: newState(), links: links}
	batches := make(chan batch)
	jobs := make(chan job)
	outs := make(chan outcome, opts.Workers)
	var wg sync.WaitGroup
	wg.Go(func() {
		lister{root: root, path: plan.Root, opts: opts}.run(pass, plan.Dirs, batches)
	})
	for range opts.Workers {
		wg.Go(func() {
			newWorker(links, opts).run(pass, jobs, outs)
		})
	}
	finished := o.loop(pass, batches, jobs, outs)
	cancel()
	close(jobs)
	wg.Wait()
	stopped := scan.StopNone
	if !finished {
		stopped = scan.StopOf(ctx)
	} else {
		o.tick(true)
	}
	result := o.state.result(stopped)
	result.Files = o.state.listed()
	return result
}

// orchestrator is the one goroutine that owns the pass's state.
type orchestrator struct {
	opts  Options
	state *state
	links func(rel string) target
	last  time.Time
}

// loop dispatches the job stream and folds batches and outcomes until every
// job is folded or the pass's context ends, and reports whether every job was
// folded. Once the context ends it dispatches and folds nothing more.
func (o *orchestrator) loop(ctx context.Context, batches <-chan batch, jobs chan<- job, outs <-chan outcome) bool {
	var pending []job
	inflight := 0
	listing := true
	for {
		if !listing && len(pending) == 0 && inflight == 0 {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		var send chan<- job
		var next job
		if len(pending) > 0 && inflight < o.opts.Workers {
			send, next = jobs, pending[0]
		}
		var listed <-chan batch
		if listing && len(pending) < listAhead {
			listed = batches
		}
		select {
		case <-ctx.Done():
			return false
		case b, ok := <-listed:
			if ctx.Err() != nil {
				return false
			}
			if !ok {
				listing = false
				pending = o.dispatchable(pending, o.state.hashJobs(o.opts.Large))
				continue
			}
			o.state.list(b)
			pending = o.dispatchable(pending, b.jobs)
		case send <- next:
			pending = pending[1:]
			inflight++
		case out := <-outs:
			inflight--
			if out.status == aborted || ctx.Err() != nil {
				return false
			}
			o.state.fold(out)
			o.remember(out)
			o.tick(false)
		}
	}
}

// dispatchable folds every job whose facts the store held, as if a worker
// had just read them, and appends the rest to pending.
func (o *orchestrator) dispatchable(pending, jobs []job) []job {
	for _, j := range jobs {
		if out, ok := o.reuse(j); ok {
			o.state.fold(out)
			continue
		}
		pending = append(pending, j)
	}
	o.tick(false)
	return pending
}

// reuse is the outcome a job's stored facts prove, when they prove all the
// job needs: the kind, read again through this run's role for text and code;
// the text's prose when this run reads it, its links resolved again against
// this root; the sum for a hash job. A file whose prose this run must read
// and the store lacks is read again.
func (o *orchestrator) reuse(j job) (outcome, bool) {
	f := j.cached
	if f == nil || !f.Read {
		return outcome{}, false
	}
	out := outcome{job: j, status: done, kind: f.Kind}
	if f.Kind == Text || f.Kind == Code {
		out.kind = textual(j.role)
	}
	if j.op == opHash {
		out.sum = f.Sum
		return out, f.Hashed
	}
	out.decoded, out.pixels = f.Decoded, f.Pixels
	out.zipped, out.entries, out.unpacked = f.Zipped, f.Entries, f.Unpacked
	if out.kind == Text && (o.opts.Large <= 0 || j.size < o.opts.Large) {
		if !f.Prose {
			return outcome{}, false
		}
		out.read = true
		out.prose = relinked(f.Words, f.Tasks, f.Links, o.links, j.dir, j.rel)
	}
	return out, true
}

// remember offers a folded outcome's facts to the store: what reading the
// file proved, or its sum.
func (o *orchestrator) remember(out outcome) {
	if o.opts.Store == nil || out.status != done {
		return
	}
	var f FileFacts
	if out.op == opHash {
		f.Hashed, f.Sum = true, out.sum
	} else {
		f = FileFacts{
			Read: true, Kind: out.kind, Decoded: out.decoded, Pixels: out.pixels,
			Zipped: out.zipped, Entries: out.entries, Unpacked: out.unpacked,
			Prose: out.read, Words: out.prose.words, Tasks: out.prose.tasks, Links: out.prose.rels,
		}
	}
	o.opts.Store.StoreFile(FileFact{Path: out.path, W: out.witness, Facts: f})
}

// tick publishes the progress at most once per publishEvery, and always when
// forced.
func (o *orchestrator) tick(force bool) {
	if o.opts.Sink == nil {
		return
	}
	now := o.opts.Now()
	if !force && now.Sub(o.last) < publishEvery {
		return
	}
	o.last = now
	files, bytes, hashed := o.state.counters()
	o.opts.Sink.Publish(Progress{Files: files, Bytes: bytes, Hashed: hashed, Facts: o.state.live})
}

func withDefaults(opts Options) Options {
	if opts.Workers < 1 {
		opts.Workers = defaultWorkers
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Open == nil {
		opts.Open = scan.OpenRegular
	}
	return opts
}
