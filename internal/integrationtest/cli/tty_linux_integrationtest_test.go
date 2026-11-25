//go:build linux

package cli_test

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/baalimago/duls/internal/integrationtest/itest"
)

// TestScenarioFrameIsErasedBeforeTheView proves a visual run that outlives the
// trigger draws frames, erases them, and lands its complete answer where the
// frame was: the tail after the last erase opens with the phase line, every
// phase done, then the strip, and carries the footer the provisional frame
// never prints (I6, I12).
//
// The frame paints when the walk begins, so a small tree is enough.
func TestScenarioFrameIsErasedBeforeTheView(t *testing.T) {
	t.Parallel()
	root := wide(t, 4, 50)
	writeRaw(t, root, "d0/pic.png", "a\n")
	res := itest.RunOnTTY(t, root, 150, "-m", "0", "-t", "0", "-r", "0", root)
	if res.Code != 0 || res.Stderr != "" {
		t.Fatalf("duls = %d, %q; want 0", res.Code, res.Stderr)
	}
	if count := strings.Count(res.Stdout, "\x1b[1A"); count < 2 {
		t.Fatalf("the run drew no frame to erase: %d cursor-ups", count)
	}
	frames, after, erased := itest.AfterErase(res.Stdout)
	if !erased {
		t.Fatalf("the run erased no frame: %q", res.Stdout)
	}
	if frame := itest.StripANSI(frames); strings.Contains(frame, "skipped 1") {
		t.Fatalf("a frame stated the answer's footer: %q", frame)
	}
	tail := itest.StripANSI(after)
	body := strings.Split(strings.TrimSuffix(tail, "\n"), "\n")
	if len(body) < 4 || !strings.HasPrefix(body[1], "█") || itest.ClockRE.ReplaceAllString(body[0], "#s") != "  ✓ walk #s   ✓ count #s   ✓ inspect #s" {
		t.Fatalf("the answer after the erase does not open with the phase line and the strip: %q", body)
	}
	answer := strings.Join(body[3:], "\n")
	if !strings.Contains(answer, "skipped 1") {
		t.Fatalf("the answer after the erase = %q, want the run's footer", answer)
	}
	if strings.Contains(answer, "~") || strings.Contains(answer, "partial") {
		t.Fatalf("the answer after the erase carries a provisional mark: %q", answer)
	}
}

// TestScenarioFrameDrawsTheViewItIsBuilding proves the frame draws the rows the
// walk holds while it runs: a row marked a lower bound appears before the
// answer, which no frame can show once the walk has returned and its facts are
// final (I12, I15, architecture/frame.md).
//
// The tree must keep one walker busy for more than one frame interval. A
// 300 ms deadline bounds the rest of the run, since phase 3 would otherwise
// open every one of the 24000 files.
func TestScenarioFrameDrawsTheViewItIsBuilding(t *testing.T) {
	t.Parallel()
	root := nest(t, 30, 4, 200)
	res := itest.RunOnTTY(t, root, 150, "-m", "0", "-t", "300ms", "-r", "0", root)
	if res.Code != 0 || res.Stderr != "" {
		t.Fatalf("duls = %d, %q; want 0", res.Code, res.Stderr)
	}
	drawn, _, erased := itest.AfterErase(res.Stdout)
	if !erased {
		t.Fatalf("the run drew no frame: %q", res.Stdout)
	}
	rows := itest.FrameRows(itest.StripANSI(drawn))
	for _, row := range rows {
		if strings.HasPrefix(row, "  ■ ") && strings.Contains(row, "~") {
			return
		}
	}
	t.Fatalf("no frame drew a row of the facts the walk held:\n%s", strings.Join(rows, "\n"))
}

// answer is the view a visual run wrote last: everything after the frame's
// final erase, or the whole stream when no frame was drawn.
func answer(styled string) string {
	_, after, _ := itest.AfterErase(styled)
	return after
}

// TestScenarioVisualViewAdaptsToTheTerminal proves the form gate and the width
// gate on a real pseudo-terminal: a terminal gets the strip and the palette,
// the strip spans the clamped view width, and no line is wider than it when the
// terminal is narrower than the view can render.
func TestScenarioVisualViewAdaptsToTheTerminal(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		cols  int
		width int
	}{
		{"a 60-column terminal", 60, 60},
		{"a terminal narrower than the view", 20, 40},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := itest.RunOnTTY(t, fixture(t), tt.cols)
			if res.Code != 0 || res.Stderr != "" {
				t.Fatalf("duls = %d, %q; want 0", res.Code, res.Stderr)
			}
			if !strings.Contains(res.Stdout, "\x1b[38;2;") || !strings.Contains(res.Stdout, "█") {
				t.Fatalf("a terminal got no styled strip: %q", res.Stdout)
			}
			lines := strings.Split(strings.TrimSuffix(itest.StripANSI(answer(res.Stdout)), "\n"), "\n")
			if got := utf8.RuneCountInString(lines[1]); got != tt.width {
				t.Fatalf("strip is %d columns, want the %d of the clamped width", got, tt.width)
			}
			for _, line := range lines {
				if got := utf8.RuneCountInString(line); got > tt.width {
					t.Fatalf("line is %d columns, want at most %d: %q", got, tt.width, line)
				}
			}
		})
	}
}

// TestScenarioKeyPressedDuringTheFrameLeavesNoResidue proves a key pressed
// while the frame is live never shifts it: the terminal does not echo it, so
// an Enter on the bottom row cannot scroll the screen under the frame. The
// stream is replayed on a 24-row screen whose cursor starts on the bottom row,
// where an echoed line feed would scroll the frame's top line out of its
// reach; the screen must end with the answer's phase line alone
// (architecture/frame.md).
func TestScenarioKeyPressedDuringTheFrameLeavesNoResidue(t *testing.T) {
	t.Parallel()
	root := nest(t, 30, 4, 200)
	res := itest.RunOnTTYTyping(t, root, 150, "\r", "-m", "0", "-t", "300ms", "-r", "0", root)
	if res.Code != 0 || res.Stderr != "" {
		t.Fatalf("duls = %d, %q; want 0", res.Code, res.Stderr)
	}
	screen := itest.Screen(itest.StripANSI(res.Stdout), 24, 23)
	var phases []string
	for _, row := range screen {
		if phaseRow.MatchString(row) {
			phases = append(phases, row)
		}
	}
	if len(phases) != 1 {
		t.Fatalf("the screen holds %d phase lines, want the answer's alone:\n%s", len(phases), strings.Join(screen, "\n"))
	}
}

// phaseRow is a row that is a phase line, live or answered.
var phaseRow = regexp.MustCompile(`^  [⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏·✓◐–] (walk|count|inspect)`)
