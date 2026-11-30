//go:build linux

package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baalimago/duls/internal/integrationtest/itest"
)

// sparse writes two sparse files of one size, which cost no disk and keep the
// count or phase 3 reading far longer than a signal takes to land.
func sparse(t *testing.T, ext string, size int64) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"a", "b"} {
		path := filepath.Join(root, name+ext)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestScenarioInterruptOnATerminalRendersThePartialView proves a real SIGINT
// is a cut like a spent deadline: the frame is erased, the view states what is
// held with the interrupt in its footer, and the run exits 0 with no error
// line. The walk opens no file, and the count reads 8 GiB without a deadline,
// so the signal, sent once duls holds a fixture file open, always lands while
// the count runs.
func TestScenarioInterruptOnATerminalRendersThePartialView(t *testing.T) {
	t.Parallel()
	root := sparse(t, ".txt", 4<<30)
	res := itest.RunOnTTYInterrupted(t, root, root, 150, "-m", "0", "-t", "0", "-r", "0", root)
	if res.Code != 0 || res.Stderr != "" {
		t.Fatalf("duls after SIGINT = %d, %q; want exit 0 and no error line", res.Code, res.Stderr)
	}
	view := itest.Layout(res.Stdout)
	lines := strings.Split(strings.TrimSuffix(view, "\n"), "\n")
	if footer := lines[len(lines)-1]; !strings.Contains(footer, "partial: count interrupt") || strings.Contains(footer, "deadline") {
		t.Fatalf("footer = %q, want the count named as cut by the interrupt", footer)
	}
	if !strings.HasPrefix(lines[0], "  2 files · 8.6 GB · ~") {
		t.Fatalf("totals = %q, want the walk's exact files and bytes and a lower-bound line count", lines[0])
	}
}

// TestScenarioInterruptOnAPipeStatesTheCause proves a real SIGINT ends the
// agent form's run the same way: the document of what is held names phase 3
// as cut and the interrupt as its cause, with no limit. The count skips the
// PNGs unopened, and phase 3 must hash 8 GiB; the signal is sent once duls
// holds one of them open.
func TestScenarioInterruptOnAPipeStatesTheCause(t *testing.T) {
	t.Parallel()
	root := sparse(t, ".png", 4<<30)
	doc := decodeAgent(t, itest.RunInterrupted(t, root, root, "-m", "0", "-t", "0", "-r", "0", root))
	a := doc.Accounting
	if a.Stopped != "inspect" || a.Cause != "interrupt" || a.Limit != "" {
		t.Fatalf("accounting = %+v, want phase 3 cut by an interrupt and no limit", a)
	}
	if doc.Inspect == nil || doc.Inspect.Duplicates.Exact || !doc.Totals.BytesExact || !doc.Totals.LinesExact {
		t.Fatalf("document = %+v, want exact walk and count totals and inexact duplicates", doc)
	}
}
