package frame_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baalimago/duls/internal/frame"
)

var epoch = time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)

type clock struct{ at time.Time }

func newClock() *clock { return &clock{at: epoch} }

func (c *clock) now() time.Time { return c.at }

func (c *clock) advance(d time.Duration) { c.at = c.at.Add(d) }

func static(lines ...string) func(int, int) []string {
	return func(int, int) []string { return lines }
}

// steps returns each block in turn, then the last one again.
func steps(blocks ...[]string) func(int, int) []string {
	i := 0
	return func(int, int) []string {
		block := blocks[min(i, len(blocks)-1)]
		i++
		return block
	}
}

func open(out io.Writer, c *clock, lines func(int, int) []string, trigger, interval time.Duration) frame.Rasterizer {
	return frame.New(frame.Options{
		Out:      out,
		Enabled:  true,
		Trigger:  trigger,
		Interval: interval,
		Now:      c.now,
		Lines:    lines,
	})
}

func TestDisabledWritesNothing(t *testing.T) {
	var out bytes.Buffer
	c := newClock()
	r := frame.New(frame.Options{Out: &out, Tick: time.Millisecond, Now: c.now, Lines: static("one", "two")})
	r.Start()
	for range 100 {
		c.advance(10 * time.Millisecond)
		r.Request()
	}
	r.Erase()
	if out.Len() != 0 {
		t.Fatalf("Publish.1: a disabled frame wrote %q", out.String())
	}
}

func TestTriggerDelaysFirstFrame(t *testing.T) {
	var out bytes.Buffer
	c := newClock()
	r := open(&out, c, static("one"), 400*time.Millisecond, 100*time.Millisecond)
	c.advance(399 * time.Millisecond)
	r.Request()
	if out.Len() != 0 {
		t.Fatalf("Publish.2: a frame appeared before the trigger: %q", out.String())
	}
	c.advance(time.Millisecond)
	r.Request()
	if out.Len() == 0 {
		t.Fatal("Publish.2: no frame at the trigger")
	}
}

func TestIntervalThrottles(t *testing.T) {
	var out bytes.Buffer
	c := newClock()
	n := 0
	lines := func(int, int) []string {
		n++
		return []string{fmt.Sprintf("frame %d", n)}
	}
	r := open(&out, c, lines, 0, 100*time.Millisecond)
	r.Request()
	first := out.Len()
	if first == 0 {
		t.Fatal("Publish.3: the first request drew nothing")
	}
	for range 5 {
		c.advance(10 * time.Millisecond)
		r.Request()
	}
	if out.Len() != first {
		t.Fatalf("Publish.3: a second frame landed inside the interval: %q", out.String()[first:])
	}
	c.advance(50 * time.Millisecond)
	r.Request()
	if out.Len() == first {
		t.Fatal("Publish.3: no frame after the interval")
	}
}

// slowWriter charges the clock for every block it writes, as a stalled terminal
// does.
type slowWriter struct {
	out  *bytes.Buffer
	at   *clock
	cost time.Duration
}

func (w *slowWriter) Write(p []byte) (int, error) {
	w.at.advance(w.cost)
	return w.out.Write(p)
}

// TestFrameCostStretchesTheInterval proves a frame that costs more time than the
// interval buys itself room: the next frame waits five times that cost, so a
// frame never spends more than a fifth of the run on drawing (Publish.3).
func TestFrameCostStretchesTheInterval(t *testing.T) {
	for _, tt := range []struct {
		name    string
		cost    time.Duration
		inWrite bool
	}{
		{name: "lines", cost: 4 * time.Millisecond},
		{name: "write", cost: 6 * time.Millisecond, inWrite: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			c := newClock()
			var w io.Writer = &out
			if tt.inWrite {
				w = &slowWriter{out: &out, at: c, cost: tt.cost}
			}
			n := 0
			lines := func(int, int) []string {
				if !tt.inWrite {
					c.advance(tt.cost)
				}
				n++
				return []string{fmt.Sprintf("frame %d", n)}
			}
			r := frame.New(frame.Options{Out: w, Enabled: true, Now: c.now, Lines: lines, Interval: 16 * time.Millisecond})
			r.Request()
			first := out.Len()
			if first == 0 {
				t.Fatal("Publish.3: the first request drew nothing")
			}
			c.advance(5*tt.cost - 2*time.Millisecond)
			r.Request()
			if out.Len() != first {
				t.Fatalf("Publish.3: a frame landed inside five times the last frame's cost: %q", out.String()[first:])
			}
			c.advance(3 * time.Millisecond)
			r.Request()
			if out.Len() == first {
				t.Fatal("Publish.3: no frame after five times the last frame's cost")
			}
		})
	}
}

// paintAfter draws first, then next, and returns the bytes of the repaint.
func paintAfter(t *testing.T, first, next []string) string {
	t.Helper()
	var out bytes.Buffer
	c := newClock()
	r := open(&out, c, steps(first, next), 0, 100*time.Millisecond)
	r.Request()
	drawn := out.Len()
	c.advance(100 * time.Millisecond)
	r.Request()
	return out.String()[drawn:]
}

// TestUnchangedLinesAreSkipped proves a repaint passes over an unchanged line
// and rewrites a changed one from its first changed cell (Publish.4).
func TestUnchangedLinesAreSkipped(t *testing.T) {
	repaint := paintAfter(t, []string{"alpha-one", "beta-two", "gamma-three"}, []string{"alpha-one", "beta-CHANGED", "gamma-three"})
	if !strings.Contains(repaint, "CHANGED") {
		t.Fatalf("Publish.4: the changed line was not repainted: %q", repaint)
	}
	for _, unchanged := range []string{"alpha-one", "gamma-three", "beta-"} {
		if strings.Contains(repaint, unchanged) {
			t.Fatalf("Publish.4: the unchanged text %q was repainted: %q", unchanged, repaint)
		}
	}
	if !strings.Contains(repaint, "\r\x1b[5C") {
		t.Fatalf("Publish.4: the repaint did not start at the first changed column: %q", repaint)
	}
}

// TestRepaintTouchesOnlyChangedCells proves a phase line whose spinner and
// clock moved is rewritten in those cells alone, with its colours.
func TestRepaintTouchesOnlyChangedCells(t *testing.T) {
	cyan := "\x1b[36m"
	before := "  \x1b[32m✓\x1b[0m walk <0.1s   " + cyan + "⠋\x1b[0m inspect 1.3s"
	after := "  \x1b[32m✓\x1b[0m walk <0.1s   " + cyan + "⠙\x1b[0m inspect 1.4s"
	repaint := paintAfter(t, []string{before, "rows"}, []string{after, "rows"})
	want := "\r\x1b[17C\x1b[0m" + cyan + "⠙\x1b[0m" + "\r\x1b[29C4"
	if !strings.Contains(repaint, want) {
		t.Fatalf("Publish.4: repaint = %q, want the spinner cell and the digit alone: %q", repaint, want)
	}
	for _, unchanged := range []string{"walk", "inspect", "rows"} {
		if strings.Contains(repaint, unchanged) {
			t.Fatalf("Publish.4: repaint = %q rewrote %q", repaint, unchanged)
		}
	}
	shorter := paintAfter(t, []string{"total 1.2 MB · more"}, []string{"total 1.2 MB"})
	if !strings.Contains(shorter, "\r\x1b[12C\x1b[K") {
		t.Fatalf("Publish.4: a shorter line's tail was not cleared: %q", shorter)
	}
}

// TestRepaintPlacesCellsByDisplayWidth proves a repaint lands each changed
// cell at its display column, by tui.RuneCells: a wide rune takes two, a
// combining mark none; a cell whose width changed rewrites the rest of the
// line, and a line holding a control rune is rewritten whole.
func TestRepaintPlacesCellsByDisplayWidth(t *testing.T) {
	cases := []struct {
		name       string
		prev, next string
		want       string
		absent     []string
	}{
		{"CJK", "名前 one", "名前 two", "\r\x1b[5Ctwo", []string{"名", "\x1b[2K"}},
		{"emoji", "🚀 x", "🚀 y", "\r\x1b[3Cy", []string{"🚀", "\x1b[2K"}},
		{"combining mark", "e\u0301 x", "e\u0301 y", "\r\x1b[2Cy", []string{"e\u0301", "\x1b[2K"}},
		{"width change", "ab cd", "a名 cd", "\r\x1b[1C名 cd", []string{"\x1b[2K"}},
		{"control rune", "a\tb", "a\tc", "\r\x1b[2Ka\tc", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repaint := paintAfter(t, []string{tc.prev}, []string{tc.next})
			if !strings.Contains(repaint, tc.want) {
				t.Fatalf("repaint = %q, want %q", repaint, tc.want)
			}
			for _, a := range tc.absent {
				if strings.Contains(repaint, a) {
					t.Fatalf("repaint = %q rewrote %q", repaint, a)
				}
			}
		})
	}
}

// TestFrameKeepsGeometry proves the first frame draws its block without a
// cursor move, a grown block appends its new lines, and a shrunk block clears
// the lines it no longer draws and leaves the cursor below the new block.
func TestFrameKeepsGeometry(t *testing.T) {
	thirteen := make([]string, 13)
	for i := range thirteen {
		thirteen[i] = fmt.Sprintf("row-%d", i)
	}
	var out bytes.Buffer
	r := open(&out, newClock(), static(thirteen...), 0, 100*time.Millisecond)
	r.Request()
	if out.String() != strings.Join(thirteen, "\n")+"\n" {
		t.Fatalf("Publish.5: the first frame is not the lines: %q", out.String())
	}
	grown := paintAfter(t, thirteen[:12], thirteen)
	if strings.Count(grown, "row-") != 1 || !strings.HasSuffix(grown, "row-12\n") {
		t.Fatalf("Publish.4: the grown frame = %q, want row-12 appended alone", grown)
	}
	shrunk := paintAfter(t, thirteen, thirteen[:10])
	if strings.Count(shrunk, "\x1b[2K") != 3 || !strings.HasSuffix(shrunk, "\x1b[3A\r") || strings.Contains(shrunk, "row-") {
		t.Fatalf("Publish.4: the shrunk frame = %q, want three lines cleared and the cursor below row-9", shrunk)
	}
}

// TestSizeBoundsTheBlock proves the frame asks for a block at the terminal's
// width that fits under the cursor, and passes rows 0, the compact block, for a
// terminal that reports no height: no Size, or a 0x0 pty.
func TestSizeBoundsTheBlock(t *testing.T) {
	sizes := map[string]struct {
		size       func() (int, int)
		rows, cols int
	}{
		"80x24":   {func() (int, int) { return 80, 24 }, 23, 80},
		"0x0 pty": {func() (int, int) { return 0, 0 }, 0, 0},
		"no size": {nil, 0, 0},
	}
	for name, tc := range sizes {
		var asked [][2]int
		r := frame.New(frame.Options{Out: io.Discard, Enabled: true, Size: tc.size, Now: newClock().now, Lines: func(rows, cols int) []string {
			asked = append(asked, [2]int{rows, cols})
			return []string{"x"}
		}})
		r.Request()
		if len(asked) != 1 || asked[0] != [2]int{tc.rows, tc.cols} {
			t.Fatalf("%s: asked %v, want rows %d at %d columns", name, asked, tc.rows, tc.cols)
		}
	}
}

// TestResizeRedrawsWhole proves a frame after the terminal changed size
// clears from the block's top to the end of the screen and draws every line
// whole at the new size, so no stale cell of the old layout survives.
func TestResizeRedrawsWhole(t *testing.T) {
	var out bytes.Buffer
	c := newClock()
	cols := 100
	r := frame.New(frame.Options{
		Out: &out, Enabled: true, Interval: 100 * time.Millisecond, Now: c.now,
		Size: func() (int, int) { return cols, 24 },
		Lines: func(_, columns int) []string {
			return []string{fmt.Sprintf("phase %d", columns), "strip", "total"}
		},
	})
	r.Request()
	drawn := out.Len()
	c.advance(time.Second)
	r.Request()
	if out.Len() != drawn {
		t.Fatalf("an unchanged frame at an unchanged size was repainted: %q", out.String()[drawn:])
	}
	cols = 60
	c.advance(time.Second)
	r.Request()
	redraw := out.String()[drawn:]
	if want := "\x1b[3A\r\x1b[Jphase 60\nstrip\ntotal\n"; redraw != want {
		t.Fatalf("redraw = %q, want %q", redraw, want)
	}
}

// lockedBuffer is a buffer the ticker and the test share.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestTickerRepaintsAndExits proves the ticker repaints without a request, so
// a clock moves, and that its goroutine has exited when Erase returns.
func TestTickerRepaintsAndExits(t *testing.T) {
	baseline := runtime.NumGoroutine()
	var out lockedBuffer
	var mu sync.Mutex
	n := 0
	r := frame.New(frame.Options{Out: &out, Enabled: true, Tick: time.Millisecond, Lines: func(int, int) []string {
		mu.Lock()
		defer mu.Unlock()
		n++
		return []string{fmt.Sprintf("tick %d", n)}
	}})
	r.Start()
	r.Start()
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		ticks := n
		mu.Unlock()
		if ticks >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the ticker painted %d frames in 5s, want 3", ticks)
		}
		time.Sleep(time.Millisecond)
	}
	r.Erase()
	// Erase has joined the ticker, but a goroutine past its last statement is
	// still counted until the runtime reaps it, so wait for that, not a retry.
	for deadline := time.Now().Add(5 * time.Second); runtime.NumGoroutine() > baseline; {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines = %d after Erase, want at most %d", runtime.NumGoroutine(), baseline)
		}
		runtime.Gosched()
	}
	erased := out.String()
	time.Sleep(5 * time.Millisecond)
	r.Start()
	r.Request()
	if out.String() != erased {
		t.Fatalf("Erase.2: the frame wrote after Erase: %q", out.String()[len(erased):])
	}
}

type failing struct{ attempts int }

func (f *failing) Write([]byte) (int, error) {
	f.attempts++
	return 0, errors.New("boom")
}

func TestWriteFailureDisables(t *testing.T) {
	out := &failing{}
	c := newClock()
	r := frame.New(frame.Options{Out: out, Enabled: true, Now: c.now, Lines: steps([]string{"one"}, []string{"two"})})
	r.Request()
	if out.attempts != 1 {
		t.Fatalf("Publish.7: wrote %d times, want 1", out.attempts)
	}
	c.advance(time.Second)
	r.Request()
	r.Erase()
	if out.attempts != 1 {
		t.Fatalf("Publish.7: retried the failed write %d times", out.attempts-1)
	}
}

func TestErase(t *testing.T) {
	var out bytes.Buffer
	c := newClock()
	r := open(&out, c, static("alpha", "beta", "gamma"), 0, 100*time.Millisecond)
	r.Request()
	frameAt := out.Len()
	if frameAt == 0 {
		t.Fatal("Erase.1: nothing to erase")
	}
	r.Erase()
	cleared := out.String()[frameAt:]
	if got := strings.Count(cleared, "\x1b[2K"); got != 3 || !strings.HasSuffix(cleared, "\x1b[J") {
		t.Fatalf("Erase.1: cleared %d lines, want 3 and the screen below the block's top: %q", got, cleared)
	}
	for _, text := range []string{"alpha", "beta", "gamma"} {
		if strings.Contains(cleared, text) {
			t.Fatalf("Erase.1: erased text %q: %q", text, cleared)
		}
	}
	erased := out.Len()
	c.advance(time.Second)
	r.Request()
	r.Erase()
	if out.Len() != erased {
		t.Fatalf("Erase.2: wrote after Erase: %q", out.String()[erased:])
	}
}

func TestEraseWithoutAFrame(t *testing.T) {
	var out bytes.Buffer
	r := open(&out, newClock(), static("alpha"), 0, 100*time.Millisecond)
	r.Erase()
	if out.Len() != 0 {
		t.Fatalf("Erase.1: Erase without a frame wrote %q", out.String())
	}
}

func TestFrameSkipsAnEmptyOrUnchangedBlock(t *testing.T) {
	var out bytes.Buffer
	c := newClock()
	r := open(&out, c, steps(nil, []string{"one"}, []string{"one"}), 0, 10*time.Millisecond)
	r.Request()
	if out.Len() != 0 {
		t.Fatalf("an empty block drew %q", out.String())
	}
	c.advance(10 * time.Millisecond)
	r.Request()
	drawn := out.Len()
	c.advance(10 * time.Millisecond)
	r.Request()
	if out.Len() != drawn {
		t.Fatalf("an unchanged block repainted %q", out.String()[drawn:])
	}
}
