package itest

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// PhaseLines replays a visual run's stream on a model terminal and returns
// every state the block's first line went through, in order, without colour.
// The model knows what the frame writes: text, CR, LF (as CR LF, the way a
// terminal's output processing turns it), cursor up, down and forward, erase
// line, and erase below; a colour code changes no cell. A scenario reads the phase line's
// progress from it, because a repaint writes only the cells that changed.
func PhaseLines(stream string) []string {
	var states []string
	replay(stream, 0, 0, func(rows [][]rune) {
		if len(rows) == 0 {
			return
		}
		line := strings.TrimRight(string(rows[0]), " ")
		if line != "" && (len(states) == 0 || states[len(states)-1] != line) {
			states = append(states, line)
		}
	})
	return states
}

// Screen replays a visual run's stream on a model terminal of height rows
// whose cursor starts at row start, as a terminal does: a line feed on the
// bottom row scrolls the screen up, and a cursor move stops at its edges. It
// returns the rows on screen at the end, without colour or trailing spaces.
func Screen(stream string, height, start int) []string {
	var out []string
	replay(stream, height, start, func(rows [][]rune) {
		out = out[:0]
		for _, r := range rows {
			out = append(out, strings.TrimRight(string(r), " "))
		}
	})
	return out
}

// FrameRows replays a visual run's stream as PhaseLines does and returns every
// distinct row any drawn frame held, in the order first seen, without colour:
// the rows as a person saw them, though a repaint wrote only changed cells.
func FrameRows(stream string) []string {
	seen := map[string]bool{}
	var out []string
	replay(stream, 0, 0, func(rows [][]rune) {
		for _, r := range rows {
			line := strings.TrimRight(string(r), " ")
			if line != "" && !seen[line] {
				seen[line] = true
				out = append(out, line)
			}
		}
	})
	return out
}

// replay runs stream on the model terminal and calls record with its rows
// each time the cursor moves up, that is when a frame on screen is complete
// and the next one starts, and once at the end.
func replay(stream string, height, start int, record func(rows [][]rune)) {
	rows := make([][]rune, height)
	row, col := start, 0
	at := func(r int) []rune {
		for len(rows) <= r {
			rows = append(rows, nil)
		}
		return rows[r]
	}
	for i := 0; i < len(stream); {
		switch c := stream[i]; {
		case c == '\x1b' && i+1 < len(stream) && stream[i+1] == '[':
			end := i + 2
			for end < len(stream) && (stream[end] >= '0' && stream[end] <= '9' || stream[end] == ';') {
				end++
			}
			if end >= len(stream) {
				record(rows)
				return
			}
			n, err := strconv.Atoi(stream[i+2 : end])
			if err != nil {
				n = 1
			}
			switch stream[end] {
			case 'A':
				record(rows)
				row = max(0, row-n)
			case 'B':
				row += n
				if height > 0 {
					row = min(row, height-1)
				}
			case 'C':
				col += n
			case 'K':
				line := at(row)
				if stream[i+2:end] == "2" {
					rows[row] = nil
				} else if col < len(line) {
					rows[row] = line[:col]
				}
			case 'J':
				if line := at(row); col < len(line) {
					rows[row] = line[:col]
				}
				for below := row + 1; below < len(rows); below++ {
					rows[below] = nil
				}
			}
			i = end + 1
		case c == '\r':
			col = 0
			i++
		case c == '\n':
			row, col = row+1, 0
			if height > 0 && row >= height {
				rows, row = append(rows[1:], nil), height-1
			}
			i++
		default:
			r, size := utf8.DecodeRuneInString(stream[i:])
			line := at(row)
			for len(line) <= col {
				line = append(line, ' ')
			}
			line[col] = r
			rows[row] = line
			col++
			i += size
		}
	}
	record(rows)
}
