package tui

import (
	"unicode"

	"golang.org/x/text/width"
)

// Cells is the number of terminal columns s takes when drawn, by RuneCells.
// The view measures every column with it and the frame places every repaint
// with it, so both agree on where a rune lands (architecture/tui.md).
func Cells(s string) int {
	n := 0
	for _, r := range s {
		n += RuneCells(r)
	}
	return n
}

// RuneCells is the columns one rune takes: 0 for a control, a combining or
// enclosing mark, a zero-width space or joiner, or a variation selector; 2 for
// an East Asian wide or fullwidth rune or an emoji shown as one; 1 otherwise.
func RuneCells(r rune) int {
	switch {
	case Control(r), r == 0x200b, r == 0x200c, r == 0x200d, r == 0x2060, r == 0xfeff:
		return 0
	case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r):
		return 0
	case wide(r):
		return 2
	}
	return 1
}

// Control reports a C0 or C1 control or DEL: a rune that moves the cursor or
// draws nothing, so a line holding one cannot be placed cell by cell.
func Control(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r < 0xa0)
}

// wide reports an East Asian Wide (W) or Fullwidth (F) rune by Unicode's
// EastAsianWidth table, which since Unicode 9 marks every emoji whose default
// presentation is an emoji W. An Ambiguous (A) rune, such as `·`, `…` or a
// block element, is one column, as a terminal outside a CJK locale draws it.
func wide(r rune) bool {
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return true
	}
	return false
}
