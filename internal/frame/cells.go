package frame

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/baalimago/duls/internal/tui"
)

// cell is one visible glyph of a line: a rune with the zero-width marks that
// follow it, the columns it takes, and the colour codes in force where it is
// drawn.
type cell struct {
	text  string
	width int
	style string
}

// cells splits a line into cells, measured by tui.RuneCells. It reports false
// for a line it cannot place cell by cell: an escape other than a colour code,
// a control rune, or a zero-width mark with no glyph before it.
func cells(line string) ([]cell, bool) {
	var out []cell
	style := ""
	for i := 0; i < len(line); {
		if line[i] == 0x1b {
			end := strings.IndexByte(line[i:], 'm')
			if end < 0 || !strings.HasPrefix(line[i:], "\x1b[") || strings.Trim(line[i+2:i+end], "0123456789;") != "" {
				return nil, false
			}
			code := line[i : i+end+1]
			if code == reset || code == "\x1b[m" {
				style = ""
			} else {
				style += code
			}
			i += end + 1
			continue
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		i += size
		switch w := tui.RuneCells(r); {
		case r == utf8.RuneError || tui.Control(r):
			return nil, false
		case w == 0 && len(out) == 0:
			return nil, false
		case w == 0:
			out[len(out)-1].text += string(r)
		default:
			out = append(out, cell{text: string(r), width: w, style: style})
		}
	}
	return out, true
}

// span is a run of cells to rewrite, [from, to).
type span struct{ from, to int }

// gapToMerge is the most unchanged cells two changed runs may enclose and
// still be rewritten as one: moving the cursor costs about as much.
const gapToMerge = 3

// repaint returns the bytes that turn the line prev into next with the cursor
// on that line: only the runs of cells that changed, each from its column,
// and a clear of the tail when next is narrower. A line it cannot place cell by
// cell is rewritten whole.
func repaint(prev, next string) string {
	if prev == next {
		return ""
	}
	p, okP := cells(prev)
	n, okN := cells(next)
	if !okP || !okN {
		return "\r" + clear + next
	}
	columns := make([]int, len(n)+1)
	for i, c := range n {
		columns[i+1] = columns[i] + c.width
	}
	var b strings.Builder
	for _, s := range changed(p, n) {
		b.WriteString(column(columns[s.from]))
		b.WriteString(render(n[s.from:s.to]))
	}
	if columns[len(n)] < widthOf(p) {
		b.WriteString(column(columns[len(n)]) + clearTail)
	}
	return b.String()
}

func widthOf(cs []cell) int {
	w := 0
	for _, c := range cs {
		w += c.width
	}
	return w
}

// changed lists the runs of next that differ from prev, merging runs that
// enclose at most gapToMerge unchanged cells. Once a cell of a different width
// changes, every later cell moves, so the run goes to the end.
func changed(prev, next []cell) []span {
	var spans []span
	for i := range next {
		if i < len(prev) && prev[i] == next[i] {
			continue
		}
		if i < len(prev) && prev[i].width != next[i].width {
			return append(spans, span{from: i, to: len(next)})
		}
		if n := len(spans); n > 0 && i-spans[n-1].to <= gapToMerge {
			spans[n-1].to = i + 1
			continue
		}
		spans = append(spans, span{from: i, to: i + 1})
	}
	return spans
}

func column(c int) string {
	if c == 0 {
		return "\r"
	}
	return fmt.Sprintf("\r\x1b[%dC", c)
}

// render draws cells with their colour codes and ends with a reset when a
// colour is in force.
func render(cs []cell) string {
	var b strings.Builder
	current := ""
	for _, c := range cs {
		if c.style != current {
			b.WriteString(reset + c.style)
			current = c.style
		}
		b.WriteString(c.text)
	}
	if current != "" {
		b.WriteString(reset)
	}
	return b.String()
}
