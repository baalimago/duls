// Package app is the process body of duls: it resolves the requested
// directory, walks it, counts the lines of what the view can show, and renders
// the size view, animating it on a colour terminal.
package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/baalimago/duls/internal/activity"
	"github.com/baalimago/duls/internal/agent"
	"github.com/baalimago/duls/internal/cache"
	"github.com/baalimago/duls/internal/frame"
	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/measure"
	"github.com/baalimago/duls/internal/plan"
	"github.com/baalimago/duls/internal/scan"
	"github.com/baalimago/duls/internal/tui"
	"github.com/baalimago/duls/internal/view"
)

// Request is one size view: where to look and which policies apply.
type Request struct {
	// Path is the directory to inspect; empty means the working directory.
	Path string
	// All includes hidden entries.
	All bool
	// Types measures every regular file, not only the admitted ones.
	Types bool
	// Bytes exact integers instead of SI units in the visual view.
	Bytes bool
	// JSON forces the agent document, even on a terminal.
	JSON bool
	// Mode selects the workers and the read buffer, 0 to 3.
	Mode int
	// Refresh is the record trust window; 0 disables the cache.
	Refresh time.Duration
	// Timeout is the run's deadline; 0 means none.
	Timeout time.Duration
	// Exclude leaves out the entries its patterns match, in both phases.
	Exclude scan.Exclude
}

// The composition's constants are the README's parameters.
const (
	frameInterval = 16 * time.Millisecond
	frameTick     = 100 * time.Millisecond
	// storeTail is the most the run waits after its answer for the store's
	// writer to append what is still queued (architecture/cache.md).
	storeTail = time.Second
	largeCap  = 64 << 20
	minChunk  = 16 << 10
	maxChunk  = 64 << 20
)

// Run scans the requested directory and writes its size view to the
// options' stdout. Any end of ctx, a spent deadline or an interrupt, cuts the
// phase that runs and the view states what is held (architecture/errors.md).
func Run(ctx context.Context, opts Options, req Request) error {
	root, err := resolveRoot(opts, req.Path)
	if err != nil {
		return err
	}
	preset, ok := scan.Preset(scan.Mode(req.Mode))
	if !ok {
		return fmt.Errorf("duls: mode %d is not a mode", req.Mode)
	}
	out := opts.Out()
	style := opts.styleOf()
	form := opts.formOf(out, req.JSON)
	viewOpts := view.Options{Style: style, Width: opts.widthOf(out), Bytes: req.Bytes, Limit: req.Timeout}
	planner := plan.New()
	renderer := view.New()
	now := opts.clock()
	report := newLive(planner, renderer, viewOpts, now, req.Timeout)
	raster, sink := frame.New(frame.Options{
		Out:      out,
		Enabled:  form == tui.Visual,
		Trigger:  0,
		Interval: frameInterval,
		Tick:     frameTick,
		Size:     func() (int, int) { return opts.widthOf(out), opts.heightOf(out) },
		Now:      now,
		Lines:    report.lines,
	}), scan.Sink(nil)
	// The frame and its ticker never outlive the run: a failure leaves no
	// painted progress behind the one error line (architecture/frame.md).
	// While the frame is live the terminal does not echo typed keys, so an
	// Enter cannot scroll the screen under it.
	release := func() {}
	defer func() {
		raster.Erase()
		release()
	}()
	if form == tui.Visual {
		release = tui.HoldEcho(out)
		sink = report
		report.draw(raster)
		raster.Start()
	}
	report.begin(stageWalk)
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	store := openStore(opts, root, req)
	defer store.Close()
	snapshot, err := scan.New().Walk(ctx, root, scan.WalkOptions{
		All:     req.All,
		Skip:    storeSkip(opts, root, req),
		Exclude: req.Exclude,
		Workers: preset.Workers,
		Buffer:  preset.Buffer,
		Nice:    preset.Nice,
		Lstat:   opts.Lstat,
	}, sink)
	if err != nil {
		return err
	}
	report.end(stageWalk, snapshot.Stopped)
	// The device is a fact of this run: what it holds is what the run could not
	// reach. A platform that cannot report it states no device usage, never a
	// failure (architecture/scan.md).
	if fs, err := scan.FilesystemOf(root); err == nil {
		snapshot.Filesystem = &fs
	}
	report.set(snapshot)
	// A cut walk leaves the count nothing to do: its phase stays unstarted.
	walked := snapshot.Stopped == scan.StopNone
	if walked {
		report.begin(stageCount)
	}
	large := int64(0)
	if req.Timeout > 0 {
		large = largeCap
	}
	result, err := measure.New().Count(ctx, measure.Plan{Root: root, Dirs: snapshot.Dirs}, measure.Options{
		Workers: preset.Workers,
		Chunk:   min(max(preset.Buffer, minChunk), maxChunk/preset.Workers),
		Large:   large,
		All:     req.All,
		Types:   req.Types,
		Exclude: req.Exclude,
		Store:   store,
		Sink:    countSink(sink, snapshot),
	})
	if err != nil {
		return err
	}
	measured := plan.Measured{
		Lines:       result.Named,
		Total:       result.Lines,
		Measured:    result.Measured,
		Skipped:     result.Skipped,
		Unknown:     result.Unknown,
		Unreadable:  result.Unreadable,
		ChangedDirs: result.ChangedDirs,
		IOErrors:    result.IOErrors,
		Reused:      result.Reused,
		Roles:       result.Roles,
		Stopped:     result.Stopped,
	}
	report.count(measured)
	if walked {
		report.end(stageCount, result.Stopped)
	}
	planned := planner.Plan(snapshot, measured)
	passOpts := inspect.Options{Workers: preset.Workers, Large: large, All: req.All, Exclude: req.Exclude, Store: store}
	if form == tui.Visual {
		passOpts.Sink = inspecting{report}
	}
	if planned.Totals.Stopped == scan.StopNone {
		report.begin(stageInspect)
	}
	facts := content(ctx, snapshot, planned, passOpts, activity.Options{Git: "git", Env: opts.Env})
	if facts.inspect != nil {
		report.end(stageInspect, facts.stopped())
		planned.Totals = withIOErrors(planned.Totals, facts.inspect.IOErrors)
	}
	if form == tui.Agent {
		return writeAgent(out, store, root, req.Timeout, planned, facts)
	}
	// The answer fits the terminal as it is when the answer prints.
	viewOpts.Width = opts.widthOf(out)
	lines := report.answer(planned, viewOpts, view.Content{
		Inspect: facts.inspect, Activity: facts.activity, Files: snapshot.Files, Bytes: snapshot.Bytes,
	})
	// The frame is erased before the first byte of the answer, which prints
	// whole below where the frame was (architecture/frame.md).
	raster.Erase()
	release()
	if _, err := io.WriteString(out, strings.Join(lines, "\n")+"\n"); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	store.Finish(storeTail)
	return nil
}

// withIOErrors adds phase 3's I/O errors to the one counter of the run; while
// it is above zero no total claims to be exact (architecture/errors.md).
func withIOErrors(t plan.Totals, n int) plan.Totals {
	if n > 0 {
		t.IOErrors += n
		t.BytesExact, t.LinesExact = false, false
	}
	return t
}

// contentFacts are phase 3's facts: nil when the phase never started.
type contentFacts struct {
	inspect  *inspect.Result
	activity *activity.Result
}

// stopped is why phase 3 stopped: the content pass's cause, else the log's.
func (c contentFacts) stopped() scan.Stop {
	switch {
	case c.inspect != nil && c.inspect.Stopped != scan.StopNone:
		return c.inspect.Stopped
	case c.activity != nil:
		return c.activity.Stopped
	}
	return scan.StopNone
}

// content runs phase 3 when the walk and the count finished. Its producers,
// the content pass and the version-control log, run concurrently under the
// run's context and are both joined before it returns; activity ranks at the
// join, over the files the pass listed. A context that ended after the count
// still runs them: each states that it was cut and why. A phase that never
// started, after a cut walk or count, adds nothing (architecture/inspect.md,
// architecture/activity.md).
func content(ctx context.Context, snapshot scan.Snapshot, v plan.View, opts inspect.Options, history activity.Options) contentFacts {
	if v.Totals.Stopped != scan.StopNone {
		return contentFacts{}
	}
	var (
		wg        sync.WaitGroup
		inspected inspect.Result
		log       activity.Log
	)
	wg.Go(func() {
		inspected = inspect.New().Inspect(ctx, inspect.Plan{Root: snapshot.Root, Dirs: snapshot.Dirs}, opts)
	})
	wg.Go(func() {
		log = activity.Read(ctx, snapshot.Root, history)
	})
	wg.Wait()
	ranked := activity.Rank(log, inspected.Files)
	return contentFacts{inspect: &inspected, activity: &ranked}
}

// writeAgent writes the agent document of the run and gives the store its
// tail. It
// reports an encode failure rather than falling back to the visual view, so a
// program never reads a layout it did not ask for.
func writeAgent(out io.Writer, store cache.Store, root string, limit time.Duration, v plan.View, facts contentFacts) error {
	doc, err := agent.Encode(agent.Request{Root: root, Limit: limit, View: v, Inspect: facts.inspect, Activity: facts.activity})
	if err != nil {
		return fmt.Errorf("duls: %w", err)
	}
	if _, err := out.Write(append(doc, '\n')); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	store.Finish(storeTail)
	return nil
}

// openStore opens the record store, or a disabled one when the store is off or
// unusable: a cache problem is never a run failure (I14).
func openStore(opts Options, root string, req Request) cache.Store {
	config := cache.Config{
		Dir:     opts.cacheDir(),
		Root:    root,
		Refresh: req.Refresh,
	}
	store, err := cache.Open(config)
	if err == nil {
		return store
	}
	config.Dir = ""
	store, _ = cache.Open(config)
	return store
}

// storeSkip is the store's directory when it lies inside the scanned root and
// the store is on: the walk leaves it out, so a run never reports the files it
// writes (I10). A run with the store off skips nothing.
func storeSkip(opts Options, root string, req Request) []string {
	if req.Refresh <= 0 {
		return nil
	}
	dir := opts.cacheDir()
	if dir == "" {
		return nil
	}
	resolved, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	if resolved == root || !cache.Inside(resolved, root) {
		return nil
	}
	return []string{resolved}
}

// countSink joins phase-2 counters to the walk's totals, so the frame receives
// one monotone stream across both phases (README D29). Bytes and Lines are
// already cumulative across the phases.
func countSink(sink scan.Sink, snapshot scan.Snapshot) scan.Sink {
	if sink == nil {
		return nil
	}
	return offsetSink{inner: sink, files: int64(snapshot.Files), dirs: int64(len(snapshot.Dirs))}
}

type offsetSink struct {
	inner scan.Sink
	files int64
	dirs  int64
}

func (s offsetSink) Publish(p scan.Progress) {
	p.Files += s.files
	p.Dirs += s.dirs
	s.inner.Publish(p)
}

// resolveRoot makes the requested directory absolute and resolves it, so a root
// named through a symbolic link is walked by its target (I8).
func resolveRoot(opts Options, path string) (string, error) {
	if path == "" {
		path = "."
	}
	path, err := opts.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("duls: inspect %s: %w", path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("duls: %s is not a directory", path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("duls: resolve %s: %w", path, err)
	}
	return resolved, nil
}
