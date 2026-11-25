package tui

import "testing"

// TestCellsMeasuresDisplayWidth proves the one width every column of the
// view and every repaint of the frame use: East Asian wide and fullwidth
// runes and emoji take two columns, combining marks, joiners and variation
// selectors none, and ambiguous symbols one (architecture/tui.md).
func TestCellsMeasuresDisplayWidth(t *testing.T) {
	t.Parallel()
	cases := map[string]int{
		"plain.go":                 8,
		"源码/foo.go":                11,
		"\uff46\uff55\uff4c\uff4c": 8,
		"한국어":                      6,
		"🚀 launch":                 9,
		"e\u0301te\u0301":          3,
		"a\u20dd":                  1,
		"\U0001F468\u200d\U0001F469\u200d\U0001F467": 6,
		"\u270c\ufe0f": 1,
		"· … █ ✓ ⠋":    9,
		"tab\there":    7,
		"":             0,
	}
	for s, want := range cases {
		if got := Cells(s); got != want {
			t.Errorf("Cells(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestControlIsC0C1AndDel(t *testing.T) {
	t.Parallel()
	for r, want := range map[rune]bool{'\t': true, '\x1b': true, 0x7f: true, 0x9b: true, 'a': false, 0xa0: false, '名': false} {
		if got := Control(r); got != want {
			t.Errorf("Control(%U) = %v, want %v", r, got, want)
		}
	}
}
