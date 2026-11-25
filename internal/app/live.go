package app

import (
	"sync"
	"time"

	"github.com/baalimago/duls/internal/frame"
	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/plan"
	"github.com/baalimago/duls/internal/scan"
	"github.com/baalimago/duls/internal/view"
)

// stage is one phase the phase line names, in run order.
type stage int

const (
	stageWalk stage = iota
	stageCount
	stageInspect
	stages
)

var stageNames = [stages]string{"walk", "count", "inspect"}

const (
	// flashFor is how long a finished phase stays bright.
	flashFor = 300 * time.Millisecond
	// spinEvery is how long one spinner frame shows.
	spinEvery = 100 * time.Millisecond
)

type clocked struct {
	state      view.PhaseState
	start, end time.Time
	cause      scan.Stop
}

// live is the visual run's report while it works: the phase line, the view of
// the facts held, and phase 3's sections, drawn by the planner and renderer of
// the answer (I15, architecture/frame.md). It is safe for the walk, the count,
// the content pass and the frame's ticker at once.
type live struct {
	mu       sync.Mutex
	planner  plan.Planner
	renderer view.Renderer
	opts     view.Options
	now      func() time.Time
	limit    time.Duration
	request  func()
	clocks   [stages]clocked
	progress scan.Progress
	observed bool
	snapshot *scan.Snapshot
	counted  *plan.Measured
	facts    func() inspect.Result
}

func newLive(planner plan.Planner, renderer view.Renderer, opts view.Options, now func() time.Time, limit time.Duration) *live {
	opts.Provisional = true
	return &live{planner: planner, renderer: renderer, opts: opts, now: now, limit: limit, request: func() {}}
}

// draw names the frame the model asks to repaint when its facts change.
func (l *live) draw(r frame.Rasterizer) {
	l.mu.Lock()
	l.request = r.Request
	l.mu.Unlock()
}

func (l *live) repaint() {
	l.mu.Lock()
	request := l.request
	l.mu.Unlock()
	request()
}

// begin marks a phase working from now.
func (l *live) begin(s stage) {
	l.mu.Lock()
	l.clocks[s] = clocked{state: view.Working, start: l.now()}
	l.mu.Unlock()
	l.repaint()
}

// end marks a phase finished, or cut when stop names a cause.
func (l *live) end(s stage, stop scan.Stop) {
	l.mu.Lock()
	c := &l.clocks[s]
	c.end, c.state, c.cause = l.now(), view.Done, stop
	if stop != scan.StopNone {
		c.state = view.Cut
	}
	l.mu.Unlock()
	l.repaint()
}

// set holds the walk's fact set for the frames of the later phases.
func (l *live) set(snapshot scan.Snapshot) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.snapshot = &snapshot
}

// Publish takes an observation of the walk or the count: a counter that
// falls is ignored, so the frame never moves backwards (Publish.6, D29).
func (l *live) Publish(p scan.Progress) {
	l.mu.Lock()
	grows := !l.observed || (p.Files >= l.progress.Files && p.Bytes >= l.progress.Bytes &&
		p.Lines >= l.progress.Lines && p.Dirs >= l.progress.Dirs)
	if grows {
		l.progress, l.observed = p, true
	}
	l.mu.Unlock()
	if grows {
		l.repaint()
	}
}

// inspecting is the content pass's sink: every observation carries the facts
// it holds, derived the way its result is (architecture/inspect.md).
type inspecting struct{ l *live }

func (s inspecting) Publish(p inspect.Progress) {
	s.l.mu.Lock()
	s.l.facts = p.Facts
	s.l.mu.Unlock()
	s.l.repaint()
}

// phaseLine renders the phases at this instant. The answer's settles every
// flash, because it is never repainted, and marks a phase that never started
// as skipped, because none will. A finished or cut phase shows the time locked
// when it returned.
func (l *live) phaseLine(opts view.Options, settled bool) string {
	now := l.now()
	phases := make([]view.Phase, 0, stages)
	frame := 0
	for s, c := range l.clocks {
		p := view.Phase{Name: stageNames[s], State: c.state, Cause: c.cause}
		switch c.state {
		case view.Working:
			p.Elapsed = now.Sub(c.start)
			frame = int(p.Elapsed / spinEvery)
		case view.Done, view.Cut:
			p.Elapsed = c.end.Sub(c.start)
			p.Flash = !settled && c.state == view.Done && now.Sub(c.end) < flashFor
		case view.Waiting:
			if settled {
				p.State = view.Skipped
			}
		}
		if c.cause == scan.StopDeadline {
			p.Limit = l.limit
		}
		phases = append(phases, p)
	}
	return l.renderer.PhaseLine(phases, frame, opts)
}

// lines draws the frame at the terminal's width from the facts held right
// now: the walk's live tree, then its snapshot with the count's progress, then
// the count's result and phase 3's facts. Every value the run has not proved
// stays marked (architecture/view.md). When the report is taller than rows, or
// the height is unknown, the frame keeps the phase line, the strip and the
// totals, because the cursor cannot reach a row the terminal scrolled away.
func (l *live) lines(rows, columns int) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	opts := l.opts
	opts.Width = columns
	var snapshot scan.Snapshot
	switch {
	case l.progress.Tree != nil && l.snapshot == nil:
		snapshot = l.progress.Tree()
	case l.snapshot != nil:
		snapshot = *l.snapshot
	default:
		snapshot = scan.Snapshot{Files: int(l.progress.Files), Bytes: l.progress.Bytes, Stopped: scan.StopDeadline}
	}
	measured := plan.Measured{Total: l.progress.Lines, Measured: int(l.progress.Files)}
	if l.counted != nil {
		measured = *l.counted
	}
	body := l.renderer.Lines(l.planner.Plan(snapshot, measured), opts)
	report := append([]string{l.phaseLine(opts, false)}, body...)
	if l.facts != nil {
		facts := l.facts()
		report = append(report, l.renderer.Sections(view.Content{Inspect: &facts, Files: snapshot.Files, Bytes: snapshot.Bytes}, opts)...)
	}
	if rows > 0 && len(report) <= rows {
		return report
	}
	return compact(report, body, rows)
}

// count holds what the count proved, so the frames of phase 3 plan with the
// count's lines rather than its progress.
func (l *live) count(m plan.Measured) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.counted = &m
}

// compact is the phase line, the strip with its blank line, and the totals
// line, as much of it as rows allows; an unknown height (rows 0) gets all
// four, never the unbounded report.
func compact(report, body []string, rows int) []string {
	keep := 2
	if len(body) > 2 && body[1] == "" {
		keep = 4
	}
	if rows > 0 {
		keep = min(keep, rows)
	}
	return report[:min(keep, len(report))]
}

// answer is the final report: the phase line with every flash settled, the
// view, and phase 3's sections when it ran.
func (l *live) answer(v plan.View, opts view.Options, content view.Content) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines := append([]string{l.phaseLine(opts, true)}, l.renderer.Lines(v, opts)...)
	return append(lines, l.renderer.Sections(content, opts)...)
}
