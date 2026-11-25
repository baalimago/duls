package app

import (
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/plan"
	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
	"github.com/baalimago/duls/internal/tui"
	"github.com/baalimago/duls/internal/view"
)

// fakeClock is a clock a test moves by hand.
type fakeClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.at = c.at.Add(d)
	c.mu.Unlock()
}

func newReport(c *fakeClock, limit time.Duration) *live {
	return newLive(plan.New(), view.New(), view.Options{Width: 100, Style: tui.New(tui.TrueColor)}, c.now, limit)
}

func walkTree() scan.Snapshot {
	return scan.Snapshot{
		Files: 2, Bytes: 100, Stopped: scan.StopDeadline,
		Frontier: []string{"pics"},
		Types:    map[string]int{".png": 2},
		Roles:    [role.Count]int{role.Other: 2},
		Dirs: []scan.Dir{
			{Path: "", Files: 2, Bytes: 100, Kids: []scan.Child{{Name: "pics", Dir: true, Files: 2, Bytes: 100}}},
			{Path: "pics", Files: 2, Bytes: 100},
		},
	}
}

// TestLiveRendersTheFactsHeldNow proves the frame's lines come from the tree an
// observation carries, so a visual run draws its rows and type line while the
// walk still runs, under the phase line (architecture/frame.md).
func TestLiveRendersTheFactsHeldNow(t *testing.T) {
	t.Parallel()
	report := newReport(&fakeClock{}, 0)
	report.begin(stageWalk)
	report.Publish(scan.Progress{Phase: scan.PhaseWalk, Files: 2, Bytes: 100, Tree: walkTree})
	lines := report.lines(100, 100)
	joined := plain(strings.Join(lines, "\n"))
	for _, want := range []string{"⠋ walk <0.1s", "· count", "~2 files", "~100 B", "types", ".png", "pics"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("live lines =\n%s\nlack %q", joined, want)
		}
	}
	if strings.Contains(joined, "partial:") || strings.Contains(joined, "lines  ") {
		t.Fatalf("live lines =\n%s\nstate a footer or a role line the run has not proved (architecture/role.md)", joined)
	}
}

// TestLiveIgnoresFallingCounters proves an observation whose counter fell is
// dropped, so the frame never moves backwards (Publish.6).
func TestLiveIgnoresFallingCounters(t *testing.T) {
	t.Parallel()
	base := scan.Progress{Files: 10, Bytes: 1000, Lines: 100, Dirs: 3}
	for name, next := range map[string]scan.Progress{
		"files": {Files: 9, Bytes: 2000, Lines: 200, Dirs: 4},
		"bytes": {Files: 11, Bytes: 999, Lines: 200, Dirs: 4},
		"lines": {Files: 11, Bytes: 2000, Lines: 99, Dirs: 4},
		"dirs":  {Files: 11, Bytes: 2000, Lines: 200, Dirs: 2},
	} {
		report := newReport(&fakeClock{}, 0)
		requests := 0
		report.request = func() { requests++ }
		report.Publish(base)
		report.Publish(next)
		if got := report.progress; got.Files != base.Files || got.Bytes != base.Bytes || got.Lines != base.Lines || got.Dirs != base.Dirs || requests != 1 {
			t.Errorf("%s: progress = %+v after %d requests, want the baseline kept", name, report.progress, requests)
		}
	}
}

// TestLivePhaseLineFollowsThePhases proves the phase line's states: a dim
// waiting phase, a spinner and running time, a bright finish that settles
// after the flash, and a cut that names its limit or its interrupt.
func TestLivePhaseLineFollowsThePhases(t *testing.T) {
	t.Parallel()
	clock := &fakeClock{at: time.Unix(1000, 0)}
	report := newReport(clock, 2*time.Second)
	opts := view.Options{Width: 150, Style: tui.New(tui.TrueColor)}
	line := func() string { return plain(report.phaseLine(opts, false)) }
	if got := line(); got != "  · walk   · count   · inspect" {
		t.Fatalf("waiting = %q", got)
	}
	report.begin(stageWalk)
	clock.advance(1250 * time.Millisecond)
	if got := line(); got != "  ⠹ walk 1.3s   · count   · inspect" {
		t.Fatalf("working = %q", got)
	}
	report.end(stageWalk, scan.StopNone)
	report.begin(stageCount)
	flash := report.phaseLine(opts, false)
	if !strings.Contains(flash, "\x1b[1m") || plain(flash) != "  ✓ walk 1.3s   ⠋ count <0.1s   · inspect" {
		t.Fatalf("flash = %q", flash)
	}
	clock.advance(400 * time.Millisecond)
	settled := report.phaseLine(opts, false)
	if strings.Contains(settled, "\x1b[1m") {
		t.Fatalf("settled = %q, want the flash over", settled)
	}
	report.end(stageCount, scan.StopDeadline)
	if got := line(); got != "  ✓ walk 1.3s   ◐ count 0.4s · limit 2s   · inspect" {
		t.Fatalf("cut = %q", got)
	}
	report.end(stageCount, scan.StopInterrupt)
	if got := line(); !strings.Contains(got, "◐ count 0.4s · interrupt") {
		t.Fatalf("interrupt = %q", got)
	}
}

// TestLiveLocksEachPhaseTimeWhenItReturns proves a finished or cut phase shows
// the time between its start and the instant it returned, to the nearest
// tenth, however long the run goes on after it, and that the answer marks a
// phase that never started as skipped rather than still to come.
func TestLiveLocksEachPhaseTimeWhenItReturns(t *testing.T) {
	t.Parallel()
	clock := &fakeClock{at: time.Unix(1000, 0)}
	report := newReport(clock, 0)
	opts := view.Options{Width: 150}
	report.begin(stageWalk)
	clock.advance(150 * time.Millisecond)
	report.end(stageWalk, scan.StopNone)
	report.begin(stageCount)
	clock.advance(2750 * time.Millisecond)
	report.end(stageCount, scan.StopInterrupt)
	want := "  ✓ walk 0.2s   ◐ count 2.8s · interrupt   · inspect"
	if got := plain(report.phaseLine(opts, false)); got != want {
		t.Fatalf("at the cut = %q, want %q", got, want)
	}
	clock.advance(5 * time.Second)
	if got := plain(report.phaseLine(opts, false)); got != want {
		t.Fatalf("5s later = %q, want the times locked: %q", got, want)
	}
	if got := plain(report.phaseLine(opts, true)); got != "  ✓ walk 0.2s   ◐ count 2.8s · interrupt   – inspect" {
		t.Fatalf("answer = %q, want inspect marked skipped", got)
	}
}

// TestLiveCompactsToTheTerminal proves a report taller than the terminal
// shrinks the frame to the phase line, the strip and the totals, and that
// phase 3's facts join the frame as the pass publishes them.
func TestLiveCompactsToTheTerminal(t *testing.T) {
	t.Parallel()
	report := newReport(&fakeClock{}, 0)
	snapshot := walkTree()
	snapshot.Stopped, snapshot.Frontier = scan.StopNone, nil
	report.set(snapshot)
	facts := inspect.Result{Inspected: 1, Bytes: 50, Kinds: []inspect.KindFacts{{Kind: inspect.Image, Files: 1, Bytes: 50}}}
	inspecting{report}.Publish(inspect.Progress{Files: 1, Facts: func() inspect.Result { return facts }})
	full := report.lines(100, 100)
	if joined := plain(strings.Join(full, "\n")); !strings.Contains(joined, "inspected 1 of 2") || !strings.Contains(joined, "image") {
		t.Fatalf("full frame =\n%s\nlacks phase 3", joined)
	}
	short := report.lines(len(full)-1, 100)
	if len(short) != 4 || !strings.HasPrefix(plain(short[1]), "█") || !strings.Contains(short[3], "2 files") {
		t.Fatalf("compact frame = %q, want the phase line, the strip, its blank and the totals", short)
	}
	if tiny := report.lines(1, 100); len(tiny) != 1 {
		t.Fatalf("a one-row frame = %q, want the phase line", tiny)
	}
}

// plain is a line without its colour codes.
func plain(s string) string { return escape.ReplaceAllString(s, "") }

// TestLivePlansWithTheCountsResult proves the frames after the count returns
// draw the lines it proved: a file row the count's progress could not name
// shows `?`, and shows its lines once the count's result is held.
func TestLivePlansWithTheCountsResult(t *testing.T) {
	t.Parallel()
	report := newReport(&fakeClock{}, 0)
	report.set(scan.Snapshot{
		Files: 1, Bytes: 10, Types: map[string]int{".md": 1},
		Dirs: []scan.Dir{{Path: "", Files: 1, Bytes: 10, Kids: []scan.Child{{Name: "a.md", Files: 1, Bytes: 10}}}},
	})
	report.Publish(scan.Progress{Phase: scan.PhaseCount, Files: 1, Bytes: 10, Lines: 3})
	if row := rowOf(t, report.lines(100, 100), "a.md"); !strings.Contains(row, "?") {
		t.Fatalf("row during the count = %q, want its lines unknown", row)
	}
	report.count(plan.Measured{Lines: map[string]int64{"a.md": 3}, Total: 3, Measured: 1})
	if row := rowOf(t, report.lines(100, 100), "a.md"); strings.Contains(row, "?") || !strings.Contains(row, "3 lines") {
		t.Fatalf("row after the count = %q, want its 3 lines", row)
	}
}

// TestLiveFrameFollowsTheTerminalSize proves the frame is drawn at the width
// the terminal reports now, and that an unknown height (rows 0, as a 0x0 pty
// reports) gets the compact frame, never the unbounded report.
func TestLiveFrameFollowsTheTerminalSize(t *testing.T) {
	t.Parallel()
	report := newReport(&fakeClock{}, 0)
	snapshot := walkTree()
	snapshot.Stopped, snapshot.Frontier = scan.StopNone, nil
	report.set(snapshot)
	for _, width := range []int{60, 120} {
		lines := report.lines(100, width)
		if got := utf8.RuneCountInString(plain(lines[1])); got != width {
			t.Fatalf("strip at %d columns = %d wide", width, got)
		}
	}
	if full, unknown := report.lines(100, 100), report.lines(0, 100); len(full) <= 4 || len(unknown) != 4 {
		t.Fatalf("unknown height = %d lines of %d, want the 4 of the compact frame", len(unknown), len(full))
	}
}

func rowOf(t *testing.T, lines []string, name string) string {
	t.Helper()
	for _, line := range lines {
		if strings.Contains(line, name) {
			return plain(line)
		}
	}
	t.Fatalf("no line holds %q: %q", name, lines)
	return ""
}
