//go:build linux

package cli_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/baalimago/duls/internal/integrationtest/itest"
)

// spinning is a phase line state with one phase working.
var spinning = regexp.MustCompile(`[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏] (walk|count|inspect) #s`)

// TestScenarioPhaseLineShowsTheRunProgress proves the phase line on a real
// terminal: a waiting phase is a dim dot, the working phase spins with its
// running time, a finished one keeps a check and its time, and the answer
// opens with every phase checked, then the size view, then phase 3's
// sections. Two sparse 512 MiB PNGs of one size make phase 3 hash for longer
// than a tick, so the frame shows it working.
func TestScenarioPhaseLineShowsTheRunProgress(t *testing.T) {
	t.Parallel()
	root := sparse(t, ".png", 512<<20)
	writeRaw(t, root, "notes/a.md", "- [ ] one task\n")
	res := itest.RunOnTTY(t, root, 150, "-t", "0", "-r", "0", root)
	if res.Code != 0 || res.Stderr != "" {
		t.Fatalf("duls = %d, %q; want 0", res.Code, res.Stderr)
	}
	var states []string
	for _, state := range itest.PhaseLines(res.Stdout) {
		states = append(states, itest.ClockRE.ReplaceAllString(state, "#s"))
	}
	if len(states) < 3 || states[0] != "  ⠋ walk #s   · count   · inspect" {
		t.Fatalf("phase line states = %q, want the walk working first", states)
	}
	inspecting := false
	for _, state := range states {
		if spinning.MatchString(state) && strings.Contains(state, "✓ count #s") && strings.Contains(state, " inspect #s") {
			inspecting = true
		}
	}
	if !inspecting {
		t.Fatalf("phase line states = %q, want phase 3 shown working after the count", states)
	}
	final := "  ✓ walk #s   ✓ count #s   ✓ inspect #s"
	if states[len(states)-1] != final {
		t.Fatalf("last phase line = %q, want %q", states[len(states)-1], final)
	}
	report := itest.Report(res.Stdout)
	for _, want := range []string{final + "\n", "  3 files · 1.1 GB", "\n\n  inspected 3 of 3\n", "  image ", "  text             1  open tasks"} {
		if !strings.Contains(report, want) {
			t.Fatalf("report =\n%s\nlacks %q", report, want)
		}
	}
}
