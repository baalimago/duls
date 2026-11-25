// Package scan enumerates a directory tree without reading file content: a
// parallel breadth-first walk that yields exact file counts, byte totals and a
// declared completeness, plus the largest children the view's peek needs.
package scan

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/baalimago/duls/internal/role"
)

// Mode names one of the four presets -m selects (README D8).
type Mode uint8

// Modes after what the running computer fan will act like
const (
	ModeOwl        Mode = iota // 1 worker, 64 KiB readdir buffer, nice 10
	ModeDefault                // 4 workers, 256 KiB, nice 5
	ModeDrone                  // GOMAXPROCS workers, 1 MiB, nice 0
	ModeHelicopter             // 4*GOMAXPROCS workers, 4 MiB, no caps
)

// Preset returns the options of a mode.
//
//   - Reports false for a mode above ModeHelicopter and returns zero WalkOptions. (Preset.1)
//   - Fills Workers, Buffer and Nice; leaves All at zero for the caller to set
//     from flags. (Preset.2)
//   - Workers and Buffer are always at least 1. (Preset.3)
func Preset(m Mode) (WalkOptions, bool) {
	procs := runtime.GOMAXPROCS(0)
	switch m {
	case ModeOwl:
		return WalkOptions{Workers: 1, Buffer: 64 << 10, Nice: 10}, true
	case ModeDefault:
		return WalkOptions{Workers: 4, Buffer: 256 << 10, Nice: 5}, true
	case ModeDrone:
		return WalkOptions{Workers: procs, Buffer: 1 << 20, Nice: 0}, true
	case ModeHelicopter:
		return WalkOptions{Workers: 4 * procs, Buffer: 4 << 20, Nice: 0}, true
	}
	return WalkOptions{}, false
}

// WalkOptions are the parameters of one walk. The zero value walks one directory
// with one worker.
// Skip holds absolute paths of entries to leave out: a skipped directory is
// never listed and its subtree never counts, and a skipped file counts for
// nothing. The composition skips the store's directory when it lies inside the
// root, so a run never reports the files it writes (I10). Exclude leaves out the
// directories and regular files its patterns match and counts them
// (architecture/scan.md).
type WalkOptions struct {
	All     bool
	Skip    []string
	Exclude Exclude
	Workers int
	Buffer  int
	Nice    int
	// Lstat stats a directory or an entry; nil is os.Lstat. Tests inject an
	// I/O error through it.
	Lstat func(string) (fs.FileInfo, error)
}

// Stop names why a phase ended before it finished: the cause is a fact of the
// run, and every phase states it the same way (architecture/scan.md).
type Stop uint8

const (
	StopNone      Stop = iota // the phase finished
	StopDeadline              // the run's deadline cut the phase
	StopInterrupt             // an interrupt ended the run's context
)

var stopNames = [...]string{"none", "deadline", "interrupt"}

func (s Stop) String() string {
	if int(s) >= len(stopNames) {
		return "stop"
	}
	return stopNames[s]
}

// StopOf names why ctx ended: StopNone while it is live, StopDeadline for a
// spent deadline, and StopInterrupt for any other end, which only an
// interrupt causes in a run.
func StopOf(ctx context.Context) Stop {
	switch err := ctx.Err(); {
	case err == nil:
		return StopNone
	case errors.Is(err, context.DeadlineExceeded):
		return StopDeadline
	default:
		return StopInterrupt
	}
}

// Witness proves a fact about a file or a directory.
type Witness struct {
	Dev, Ino    uint64
	Size        int64
	Mod, Change time.Time
}

// Child is one named child of a directory, kept only for the six largest.
// Lines is -1 when the run has not measured it.
type Child struct {
	Name  string
	Dir   bool
	Bytes int64
	Files int
	Lines int64
}

// Dir is one directory the walk read. Path is slash-separated, relative to the
// root, and "" is the root itself. Files and Bytes are subtree totals; a total
// is a lower bound when its subtree intersects Snapshot.Frontier.
type Dir struct {
	Path    string
	Files   int
	Bytes   int64
	Kids    []Child
	Witness Witness
}

// Snapshot is one walk's fact set. Frontier contains slash-separated relative
// directory paths whose enumeration is unfinished: a subtree a deadline left
// open, one the walk was refused, or one another filesystem holds; "" means the
// root is unfinished. Types counts the proved files by their final extension,
// lowercased with its dot, and "" for a name without one; the counts sum to
// Files. Roles counts the same files by their role (architecture/role.md) and
// sums to Files too. Unreadable counts regular files whose permission was
// refused, UnreadableDirs counts the directories whose listing was refused,
// IOErrors counts the entries below the root skipped for an I/O error (EIO),
// whose directories are in Frontier, and
// OtherFilesystems counts the directories the walk left because another
// filesystem is mounted there. Excluded counts the directories and regular
// files an exclude pattern left out, and Exclude holds the patterns in the
// order given. Filesystem is the usage of the device that holds the root, which
// the composition fills when it can read it; the walk leaves it nil.
type Snapshot struct {
	Root             string
	Dirs             []Dir
	Frontier         []string
	Types            map[string]int
	Roles            [role.Count]int
	Files            int
	Bytes            int64
	Unreadable       int
	UnreadableDirs   int
	IOErrors         int
	OtherFilesystems int
	Excluded         int
	Exclude          []string
	Filesystem       *Filesystem
	Stopped          Stop
}

// Sink receives monotone progress from a walk or a count (README D29).
type Sink interface {
	// Publish records one observation.
	//
	//   - Files, Bytes, Lines and Dirs are cumulative counters; each is greater
	//     than or equal to its value in the previous observation of the same
	//     phase. (Publish.1)
	//   - A walk publishes after each 4096 files per worker and after each
	//     directory it lists, with PhaseWalk and cumulative Files, Bytes and Dirs
	//     counters; Bytes is the byte total of the files already counted, and
	//     Lines is zero during the walk. Dirs counts completed directories. The
	//     observation carries Tree. (Publish.2, D29)
	//   - Publish never blocks: a sink that cannot keep up drops the update. (Publish.3)
	Publish(p Progress)
}

// Progress is one cumulative observation of work done. Files counts completed
// files, Bytes counts their bytes, Lines counts measured lines, and Dirs counts
// completed directories.
type Progress struct {
	Phase Phase
	Files int64
	Bytes int64
	Lines int64
	Dirs  int64
	// Tree, when not nil, returns the fact set the walk holds at this moment,
	// declared as an unfinished walk: the directories it has listed carry the
	// partial totals they proved, and Frontier names every open subtree. The
	// call takes the walk's aggregate lock and builds the fact set, so a sink
	// calls it only for an observation it renders. A count phase leaves it nil,
	// because its facts are the walk's snapshot.
	Tree func() Snapshot
}

// Phase names the stage that produced a Progress.
type Phase uint8

const (
	PhaseWalk Phase = iota
	PhaseCount
)

// Walker enumerates a tree without reading file content.
type Walker interface {
	// Walk enumerates root and returns its fact set.
	//
	//   - Dirs is in DirSeq order: a depth-first flatten, root first, siblings
	//     by subtree bytes descending then name; the order is total. (Walk.1)
	//   - The result is a fact set with declared completeness; every reported
	//     directory is enumerated, and Frontier identifies each unfinished
	//     subtree after a deadline. (Walk.2, I1, I9, I18)
	//   - Only readdir and lstat are used; no regular file is opened. (Walk.3, I16)
	//   - The fact set is independent of Workers and of interleaving; a tie
	//     inside a directory breaks by name. (Walk.4, I17)
	//   - Kids holds at most the six largest children by bytes, ties by name,
	//     and no per-file value survives the walk. (Walk.5, I21)
	//   - Any end of ctx returns the facts held, Stopped set to StopOf(ctx),
	//     and a nil error: a spent deadline and an interrupt are both a cut.
	//     The files and bytes counted inside a directory the cut left open stay
	//     in the totals as lower bounds. (Walk.6, I11)
	//   - A directory below the root that vanished, or was swapped for a file
	//     or a symlink, since its parent was listed is abandoned: it adds no
	//     fact and the walk continues; a child entry that vanished before its
	//     stat is skipped. A directory below the root whose stat or listing is
	//     refused for permission is not a failure: it stays open in Frontier,
	//     is counted in UnreadableDirs, and the walk continues. Permission
	//     refusal for a regular file keeps its file and byte facts and
	//     increments Unreadable. An entry below the root whose stat or listing
	//     fails with EIO is skipped and counted in IOErrors, and its directory
	//     stays open in Frontier, so every total above it is a lower bound. Any
	//     other stat or listing failure, and any failure at the root or a root
	//     that is not a directory, returns a wrapped error and no snapshot.
	//     (Walk.7, I24)
	//   - Every goroutine it started has exited before it returns. (Walk.8, I19)
	//   - A root named through a symlink is resolved before the walk starts, and
	//     hidden entries are skipped unless All is true; only regular files
	//     count, and no symlink below the root is followed. A directory whose
	//     device is not the root's is not entered: another filesystem is mounted
	//     there, so it is left open in Frontier, counted in OtherFilesystems, and
	//     the walk continues. A directory or regular file an Exclude pattern
	//     matches is left out and counted in Excluded; a hidden entry, a Skip
	//     path, a symlink or a special file is never tested
	//     (architecture/scan.md). (Walk.9, I8)
	//   - On failure, the first observed failure cancels remaining work and no
	//     snapshot is returned. (Walk.10, I20)
	Walk(ctx context.Context, root string, opts WalkOptions, sink Sink) (Snapshot, error)
}

// New returns the walker.
func New() Walker {
	return walker{}
}

type walker struct{}

func (walker) Walk(ctx context.Context, root string, opts WalkOptions, sink Sink) (Snapshot, error) {
	if opts.Workers < 1 {
		opts.Workers = 1
	}
	resolved, err := resolveRoot(root)
	if err != nil {
		return Snapshot{}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return Snapshot{}, fmt.Errorf("scan: stat root: %w", err)
	}
	if !info.IsDir() {
		return Snapshot{}, fmt.Errorf("scan: root is not a directory: %s", root)
	}
	return newWalk(resolved, WitnessOf(info).Dev, opts, sink).run(ctx)
}

// newWalk assembles one walk. dev is the root's device: the walk never enters a
// directory on another device, because another filesystem is mounted there and
// its entries are not part of the tree it reports (architecture/scan.md).
func newWalk(root string, dev uint64, opts WalkOptions, sink Sink) *walk {
	w := &walk{
		opts:     opts,
		sink:     sink,
		root:     root,
		dev:      dev,
		prefix:   slashPrefix(root),
		skips:    skipSet(opts.Skip),
		census:   map[string]int{},
		rootNode: &dirNode{path: "", name: ""},
	}
	w.tree = w.liveSnapshot
	return w
}

// run walks the tree and returns its fact set; an end of ctx is a cut, and
// its cause is the snapshot's Stopped.
func (w *walk) run(ctx context.Context) (Snapshot, error) {
	inner, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	defer cancel()
	if err := w.walk(inner); err != nil {
		return Snapshot{}, err
	}
	stopped := StopNone
	if !w.rootNode.done {
		stopped = StopOf(ctx)
	}
	return w.snapshot(stopped), nil
}

func resolveRoot(root string) (string, error) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("scan: stat root: %w", err)
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf("scan: stat root: %w", err)
	}
	return abs, nil
}

type dirNode struct {
	path    string
	name    string
	parent  *dirNode
	witness Witness
	listed  bool
	done    bool
	pending int
	files   int
	bytes   int64
	unread  int
	fileK   []Child
	dirs    []*dirNode
}

type walk struct {
	opts     WalkOptions
	sink     Sink
	root     string
	dev      uint64
	prefix   string
	skips    map[string]bool
	rootNode *dirNode
	cancel   context.CancelFunc

	aggMu sync.Mutex

	refMu   sync.Mutex
	refused []string

	ioMu     sync.Mutex
	ioDirs   []string
	ioErrors int

	fsMu    sync.Mutex
	foreign []string

	errMu sync.Mutex
	err   error

	files    atomic.Int64
	bytes    atomic.Int64
	dirs     atomic.Int64
	excluded atomic.Int64
	pubMu    sync.Mutex

	// census and roles count the extensions and roles of every file the walk
	// counted, guarded by aggMu; tree is the sink's view of the facts held at
	// one observation.
	census map[string]int
	roles  [role.Count]int
	tree   func() Snapshot
}

func (w *walk) walk(ctx context.Context) error {
	level := []*dirNode{w.rootNode}
	for len(level) > 0 {
		if ctx.Err() != nil || w.failure() != nil {
			break
		}
		level = w.band(ctx, level)
	}
	return w.failure()
}

func (w *walk) failure() error {
	w.errMu.Lock()
	defer w.errMu.Unlock()
	return w.err
}

func (w *walk) fail(err error) {
	w.errMu.Lock()
	if w.err == nil {
		w.err = err
	}
	w.errMu.Unlock()
	w.cancel()
}

func (w *walk) band(ctx context.Context, level []*dirNode) []*dirNode {
	var mu sync.Mutex
	var next []*dirNode
	var index atomic.Int64
	var wg sync.WaitGroup
	workers := min(w.opts.Workers, len(level))
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			var local []*dirNode
			for {
				i := int(index.Add(1)) - 1
				if i >= len(level) || ctx.Err() != nil {
					break
				}
				node := level[i]
				if err := w.list(ctx, node, &local); err != nil {
					w.fail(err)
					break
				}
			}
			if len(local) > 0 {
				mu.Lock()
				next = append(next, local...)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return next
}

func (w *walk) list(ctx context.Context, node *dirNode, next *[]*dirNode) error {
	path := w.abs(node.path)
	info, err := w.lstat(path)
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("scan: stat %s: %w: %s", path, ErrChanged, info.Mode().Type())
	}
	if err != nil {
		return w.lost(node, path, err)
	}
	witness := WitnessOf(info)
	if node.path != "" && w.dev != 0 && witness.Dev != w.dev {
		w.elsewhere(node)
		return nil
	}
	entries, err := readDir(path)
	if err != nil {
		return w.lost(node, path, err)
	}
	w.markListed(node, witness)
	var got gathered
	for _, entry := range entries {
		name := entry.Name()
		if !w.opts.All && strings.HasPrefix(name, ".") {
			continue
		}
		rel := joinPath(node.path, name)
		if w.skipped(rel) {
			continue
		}
		if entry.IsDir() {
			if w.excludes(rel) {
				continue
			}
			child := &dirNode{path: rel, name: name, parent: node}
			got.dirs = append(got.dirs, child)
			*next = append(*next, child)
			continue
		}
		if entry.Type().IsRegular() && w.excludes(rel) {
			continue
		}
		childPath := w.abs(rel)
		entryInfo, err := w.lstat(childPath)
		if err != nil {
			if errors.Is(err, syscall.EIO) {
				w.ioError(node.path)
				continue
			}
			if errors.Is(err, fs.ErrPermission) && entry.Type().IsRegular() {
				got.refuse(name, role.Of(rel))
				if got.files%progressStride == 0 {
					w.record(node, &got)
					w.publish()
				}
				continue
			}
			if vanished(err) {
				continue
			}
			return fmt.Errorf("scan: stat %s: %w", childPath, err)
		}
		if !entryInfo.Mode().IsRegular() {
			continue
		}
		got.count(name, entryInfo.Size(), role.Of(rel))
		if got.files%progressStride == 0 {
			w.record(node, &got)
			w.publish()
		}
	}
	w.record(node, &got)
	w.finish(node)
	w.publish()
	return nil
}

// refuse records a directory whose listing was refused: the subtree stays open
// in the frontier, is counted, and holds no fact (architecture/scan.md).
// lost settles a directory below the root that the walk could not list: one
// that vanished, or was swapped for a file or a symlink since its parent was
// listed, is abandoned; a refused one is abandoned and declared. Anything
// else, and any failure at the root, is the walk's error.
func (w *walk) lost(node *dirNode, path string, err error) error {
	switch {
	case node.path != "" && vanished(err):
		w.abandon(node)
		return nil
	case node.path != "" && errors.Is(err, fs.ErrPermission):
		w.refuse(node)
		return nil
	case node.path != "" && errors.Is(err, syscall.EIO):
		w.ioError(node.path)
		w.abandon(node)
		return nil
	}
	return fmt.Errorf("scan: read %s: %w", path, err)
}

// ioError counts an entry an I/O error (EIO) made the walk skip, and leaves the
// directory that held it, or that could not be listed, open, so every total
// above it is a lower bound (architecture/scan.md).
func (w *walk) ioError(dir string) {
	w.ioMu.Lock()
	w.ioErrors++
	w.ioDirs = append(w.ioDirs, dir)
	w.ioMu.Unlock()
}

func (w *walk) lstat(path string) (fs.FileInfo, error) {
	if w.opts.Lstat != nil {
		return w.opts.Lstat(path)
	}
	return os.Lstat(path)
}

func (w *walk) refuse(node *dirNode) {
	w.refMu.Lock()
	w.refused = append(w.refused, node.path)
	w.refMu.Unlock()
	w.abandon(node)
}

// elsewhere records a directory the walk did not enter because another
// filesystem is mounted there: its subtree stays open in the frontier, is
// counted, and holds no fact (architecture/scan.md).
func (w *walk) elsewhere(node *dirNode) {
	w.fsMu.Lock()
	w.foreign = append(w.foreign, node.path)
	w.fsMu.Unlock()
	w.abandon(node)
}

// abandon completes a directory the walk proved nothing about, so its ancestors
// close as if it were empty and the facts the walk did prove still reach the
// root. A directory that vanished before the walk listed it is abandoned, and a
// refused one is abandoned and declared (architecture/scan.md).
func (w *walk) abandon(node *dirNode) {
	w.aggMu.Lock()
	node.done = true
	parent := node.parent
	if parent != nil {
		parent.pending--
	}
	w.aggMu.Unlock()
	w.finish(parent)
}

// gathered is one listing's proof, accumulated by the worker that owns the
// listing so the shared tree is touched once per batch, not once per file.
type gathered struct {
	files  int
	bytes  int64
	unread int
	kids   []Child
	dirs   []*dirNode
	ext    map[string]int
	roles  [role.Count]int
}

// count records one proved file: its bytes, its place among the directory's
// largest files, its final extension and its role.
func (g *gathered) count(name string, size int64, r role.Role) {
	g.bytes += size
	g.kids = keepLargest(g.kids, Child{Name: name, Bytes: size, Lines: -1})
	g.census(name, r)
}

// refuse records a file whose size the walk could not read: it counts toward the
// totals and the census, and never toward the largest children, because a known
// child states its own bytes (architecture/scan.md).
func (g *gathered) refuse(name string, r role.Role) {
	g.unread++
	g.census(name, r)
}

func (g *gathered) census(name string, r role.Role) {
	g.files++
	if g.ext == nil {
		g.ext = map[string]int{}
	}
	g.ext[role.Ext(name)]++
	g.roles[r]++
}

// record folds one batch into the directory and every ancestor, so each node's
// files, bytes and unreadable count are the subtree total the walk holds right
// now, including the directories it has not finished (architecture/scan.md).
func (w *walk) record(node *dirNode, g *gathered) {
	if g.files == 0 && len(g.dirs) == 0 {
		return
	}
	w.aggMu.Lock()
	defer w.aggMu.Unlock()
	for at := node; at != nil; at = at.parent {
		at.files += g.files
		at.bytes += g.bytes
		at.unread += g.unread
	}
	for _, kid := range g.kids {
		node.fileK = keepLargest(node.fileK, kid)
	}
	node.dirs = append(node.dirs, g.dirs...)
	node.pending += len(g.dirs)
	for ext, count := range g.ext {
		w.census[ext] += count
	}
	for r, count := range g.roles {
		w.roles[r] += count
	}
	w.files.Add(int64(g.files))
	w.bytes.Add(g.bytes)
	*g = gathered{}
}

// markListed records a successful listing of a directory and its witness.
func (w *walk) markListed(node *dirNode, witness Witness) {
	w.aggMu.Lock()
	node.listed = true
	node.witness = witness
	w.aggMu.Unlock()
}

func (w *walk) publish() {
	if w.sink == nil {
		return
	}
	w.pubMu.Lock()
	defer w.pubMu.Unlock()
	w.sink.Publish(Progress{
		Phase: PhaseWalk,
		Files: w.files.Load(),
		Bytes: w.bytes.Load(),
		Dirs:  w.dirs.Load(),
		Tree:  w.tree,
	})
}

// liveSnapshot is the fact set the walk holds at one observation, declared as
// an unfinished walk: a run that is still counting has proved nothing final
// (architecture/frame.md).
func (w *walk) liveSnapshot() Snapshot {
	return w.snapshot(StopDeadline)
}

func (w *walk) finish(node *dirNode) {
	w.aggMu.Lock()
	defer w.aggMu.Unlock()
	for node != nil && node.listed && !node.done && node.pending == 0 {
		node.done = true
		w.dirs.Add(1)
		parent := node.parent
		if parent != nil {
			parent.pending--
		}
		node = parent
	}
}

func (w *walk) abs(rel string) string {
	if rel == "" {
		return w.root
	}
	return filepath.Join(w.root, filepath.FromSlash(rel))
}

// skipped reports whether rel is a Skip path.
func (w *walk) skipped(rel string) bool {
	return len(w.skips) > 0 && w.skips[w.abs(rel)]
}

// excludes reports whether a pattern matches rel, and counts it (architecture/scan.md).
func (w *walk) excludes(rel string) bool {
	if len(w.opts.Exclude.tests) == 0 || w.opts.Exclude.Match(w.prefix+rel) == Kept {
		return false
	}
	w.excluded.Add(1)
	return true
}

// slashPrefix is the root in slash form, ending in '/'.
func slashPrefix(root string) string {
	prefix := filepath.ToSlash(root)
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return prefix
}

func skipSet(paths []string) map[string]bool {
	if len(paths) == 0 {
		return nil
	}
	set := make(map[string]bool, len(paths))
	for _, path := range paths {
		if path != "" {
			set[filepath.Clean(path)] = true
		}
	}
	return set
}

func (w *walk) snapshot(stopped Stop) Snapshot {
	w.aggMu.Lock()
	defer w.aggMu.Unlock()
	frontier := w.frontier()
	w.refMu.Lock()
	frontier = append(frontier, w.refused...)
	unreadableDirs := len(w.refused)
	w.refMu.Unlock()
	w.fsMu.Lock()
	frontier = append(frontier, w.foreign...)
	otherFilesystems := len(w.foreign)
	w.fsMu.Unlock()
	w.ioMu.Lock()
	frontier = append(frontier, w.ioDirs...)
	ioErrors := w.ioErrors
	w.ioMu.Unlock()
	slices.Sort(frontier)
	frontier = slices.Compact(frontier)
	snapshot := Snapshot{
		Root:             w.root,
		Frontier:         frontier,
		UnreadableDirs:   unreadableDirs,
		IOErrors:         ioErrors,
		OtherFilesystems: otherFilesystems,
		Excluded:         int(w.excluded.Load()),
		Exclude:          w.opts.Exclude.Patterns(),
		Stopped:          stopped,
	}
	if w.rootNode.listed {
		snapshot.Files = w.rootNode.files
		snapshot.Bytes = w.rootNode.bytes
		snapshot.Unreadable = w.rootNode.unread
		snapshot.Types = maps.Clone(w.census)
		snapshot.Roles = w.roles
	}
	w.flatten(w.rootNode, &snapshot.Dirs)
	return snapshot
}

// frontier names every subtree whose facts are still open: a directory the walk
// has not listed, and a directory whose own entries it is still counting, which
// no child can report for it (architecture/scan.md).
func (w *walk) frontier() []string {
	var out []string
	var visit func(node *dirNode)
	visit = func(node *dirNode) {
		if node.done {
			return
		}
		if !node.listed || node.pending == 0 {
			out = append(out, node.path)
			return
		}
		for _, child := range node.dirs {
			visit(child)
		}
	}
	visit(w.rootNode)
	slices.Sort(out)
	return out
}

func (w *walk) flatten(node *dirNode, out *[]Dir) {
	if !node.listed {
		return
	}
	dir := Dir{
		Path:    node.path,
		Files:   node.files,
		Bytes:   node.bytes,
		Witness: node.witness,
	}
	kids := slices.Clone(node.fileK)
	for _, child := range node.dirs {
		if !child.listed {
			continue
		}
		kids = append(kids, Child{
			Name:  child.name,
			Dir:   true,
			Bytes: child.bytes,
			Files: child.files,
			Lines: -1,
		})
	}
	dir.Kids = largest(kids, kidLimit)
	*out = append(*out, dir)
	children := slices.Clone(node.dirs)
	slices.SortFunc(children, func(a, b *dirNode) int {
		if a.bytes != b.bytes {
			return cmpDesc(a.bytes, b.bytes)
		}
		return strings.Compare(a.name, b.name)
	})
	for _, child := range children {
		w.flatten(child, out)
	}
}

const (
	progressStride = 4096
	kidLimit       = 6
)

func keepLargest(kids []Child, child Child) []Child {
	kids = append(kids, child)
	slices.SortFunc(kids, compareChild)
	if len(kids) > kidLimit {
		kids = kids[:kidLimit]
	}
	return kids
}

func largest(kids []Child, limit int) []Child {
	slices.SortFunc(kids, compareChild)
	if len(kids) > limit {
		kids = kids[:limit]
	}
	return kids
}

func compareChild(a, b Child) int {
	if a.Bytes != b.Bytes {
		return cmpDesc(a.Bytes, b.Bytes)
	}
	return strings.Compare(a.Name, b.Name)
}

func cmpDesc(a, b int64) int {
	switch {
	case a > b:
		return -1
	case a < b:
		return 1
	default:
		return 0
	}
}

func joinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}
