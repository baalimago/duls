// Package frame draws the live report into a terminal while a run works and
// erases it before the answer is written.
package frame

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Options configure one rasterizer. Size reports the terminal's columns and
// rows now, 0 for what it cannot tell; nil is an unknown size. Lines returns
// the block to draw at a width of columns: rows, when above zero, is the most
// lines the terminal keeps under the cursor and the block must fit it; zero
// means the height is unknown, and the block must be the compact one. Tick,
// when above zero, repaints that often without an observation, so a clock on
// screen moves.
type Options struct {
	Out      io.Writer
	Enabled  bool
	Trigger  time.Duration
	Interval time.Duration
	Tick     time.Duration
	Size     func() (columns, rows int)
	Now      func() time.Time
	Lines    func(rows, columns int) []string
}

// Rasterizer draws the live report into a terminal.
type Rasterizer interface {
	// Request asks for a frame: an observation arrived.
	//
	//   - It is a no-op when Enabled is false, for every call; a disabled frame
	//     emits no escape sequence. (Publish.1, I5)
	//   - The first frame appears no earlier than Trigger after New. (Publish.2, I12)
	//   - At most one frame is written per Interval, and never sooner than five
	//     times the cost of the last frame, so the frames take at most a fifth of
	//     the run's time. (Publish.3, I12, D29)
	//   - A frame is written only when its lines differ from the frame on
	//     screen. An unchanged line is passed over; a changed line is rewritten
	//     from its first changed cell, span by span, so a clock rewrites its
	//     digits and a spinner its one cell; new lines are appended and lines
	//     no longer drawn are cleared. (Publish.4, I12)
	//   - The frame is exactly the lines Lines returns for the size Size
	//     reports now; it adds and drops none. (Publish.5, I3, I6, I13, I15)
	//   - When the size changed since the last frame, the frame is cleared from
	//     its top to the end of the screen and drawn whole at the new size.
	//   - A write failure disables the rasterizer for the rest of the run; it
	//     never returns an error, never panics and never retries. (Publish.7)
	Request()

	// Start starts the ticker, which requests a frame every Tick until Erase.
	// A second Start does nothing.
	Start()

	// Erase stops the ticker, waits for its goroutine to exit, and removes the
	// frame.
	//
	// - It clears exactly the lines of the last frame, and lines nothing else.
	//   (Erase.1)
	// - After Erase, Request writes nothing and a second Erase writes nothing.
	//   (Erase.2)
	Erase()
}

// New returns a rasterizer for one run.
func New(opts Options) Rasterizer {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &raster{opts: opts, start: opts.Now(), stop: make(chan struct{}), done: make(chan struct{})}
}

// frameDuty makes the interval at least this many times the cost of the last
// frame, so a frame spends at most a fifth of the run on drawing.
const frameDuty = 5

type raster struct {
	opts Options

	mu       sync.Mutex
	start    time.Time
	lastAt   time.Time
	lastCost time.Duration
	last     []string
	columns  int
	rows     int
	drawn    bool
	erased   bool
	failed   bool

	once    sync.Once
	started bool
	stop    chan struct{}
	done    chan struct{}
}

func (r *raster) Request() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.opts.Enabled || r.failed || r.erased || r.opts.Lines == nil || !r.due() {
		return
	}
	start := r.opts.Now()
	defer func() {
		r.lastAt = r.opts.Now()
		r.lastCost = r.lastAt.Sub(start)
	}()
	columns, rows := r.size()
	lines := r.opts.Lines(max(0, rows-1), columns)
	resized := r.drawn && (columns != r.columns || rows != r.rows)
	if len(lines) == 0 || (r.drawn && !resized && equal(r.last, lines)) {
		return
	}
	bytes := paint(r.last, lines)
	if resized {
		bytes = redraw(len(r.last), lines)
	}
	if err := r.write(bytes); err != nil {
		r.failed = true
		return
	}
	r.last, r.drawn, r.columns, r.rows = lines, true, columns, rows
}

func (r *raster) size() (int, int) {
	if r.opts.Size == nil {
		return 0, 0
	}
	return r.opts.Size()
}

func (r *raster) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started || r.erased || !r.opts.Enabled || r.opts.Tick <= 0 {
		return
	}
	select {
	case <-r.stop:
		return
	default:
	}
	r.started = true
	go func() {
		defer close(r.done)
		ticker := time.NewTicker(r.opts.Tick)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				r.Request()
			case <-r.stop:
				return
			}
		}
	}()
}

func (r *raster) Erase() {
	r.once.Do(func() { close(r.stop) })
	r.mu.Lock()
	started := r.started
	r.mu.Unlock()
	if started {
		<-r.done
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.erased = true
	if !r.opts.Enabled || r.failed || len(r.last) == 0 {
		return
	}
	if err := r.write(eraseSeq(len(r.last))); err != nil {
		r.failed = true
	}
	r.last = nil
}

func (r *raster) due() bool {
	now := r.opts.Now()
	if !r.drawn {
		return now.Sub(r.start) >= r.opts.Trigger
	}
	return now.Sub(r.lastAt) >= max(r.opts.Interval, frameDuty*r.lastCost)
}

func (r *raster) write(s string) error {
	if s == "" {
		return nil
	}
	if r.opts.Out == nil {
		return fmt.Errorf("frame: no stream")
	}
	_, err := io.WriteString(r.opts.Out, s)
	return err
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// paint returns the bytes that turn the block prev on screen into next. The
// cursor starts and ends on column 0 of the line below the block.
func paint(prev, next []string) string {
	var b strings.Builder
	if len(prev) > 0 {
		fmt.Fprintf(&b, "\x1b[%dA\r", len(prev))
	}
	for i, line := range next {
		switch {
		case i >= len(prev):
			b.WriteString(line + "\n")
		default:
			b.WriteString(repaint(prev[i], line))
			b.WriteString(down)
		}
	}
	if extra := len(prev) - len(next); extra > 0 {
		for range extra {
			b.WriteString(clear + down)
		}
		fmt.Fprintf(&b, "\x1b[%dA\r", extra)
	}
	return b.String()
}

// eraseSeq clears height lines above the cursor and everything below the
// block's top, so an echo the terminal wrote below the block, such as `^C` or
// typed-ahead keys, goes too; the cursor is left at the top of the cleared
// block.
func eraseSeq(height int) string {
	if height <= 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(up)
	for i := range height {
		b.WriteString(clear)
		if i < height-1 {
			b.WriteString(up)
		}
	}
	return b.String() + clearBelow
}

// redraw clears the block of height lines and everything below it, and draws
// lines whole: the terminal changed size, so no cell is where it was.
func redraw(height int, lines []string) string {
	var b strings.Builder
	if height > 0 {
		fmt.Fprintf(&b, "\x1b[%dA", height)
	}
	b.WriteString("\r" + clearBelow)
	for _, line := range lines {
		b.WriteString(line + "\n")
	}
	return b.String()
}

const (
	clear      = "\x1b[2K"
	clearBelow = "\x1b[J"
	clearTail  = "\x1b[K"
	reset      = "\x1b[0m"
	up         = "\x1b[1A\r"
	down       = "\r\x1b[1B"
)
