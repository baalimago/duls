//go:build linux

package cli_test

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/baalimago/duls/internal/integrationtest/itest"
)

// rowLine is one top-level row of a -bytes layout: its name, its files (or
// "-" for a file) and its exact bytes; a promoted row's name is indented.
var rowLine = regexp.MustCompile(`^  (\S.*?)\s+(\d+|-)\s+(\d+) B\s`)

// totalsLine is the layout's totals line under -bytes.
var totalsLine = regexp.MustCompile(`^  (\d+) files · (\d+) B`)

// TestScenarioRenderedRowsSumToTheTotalsLine proves the visual rows account
// for every file and byte the totals line states, a file row counting one
// file: the root's files beyond the six the walk names fold into
// `+N smaller`, never vanish.
func TestScenarioRenderedRowsSumToTheTotalsLine(t *testing.T) {
	t.Parallel()
	res := itest.RunVisual(t, flatRoot(t), 150, "-r", "0", "-bytes")
	if res.Code != 0 || res.Stderr != "" {
		t.Fatalf("duls = %d, %q; want 0", res.Code, res.Stderr)
	}
	var wantFiles, files int
	var wantBytes, bytes int64
	folded := ""
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		if m := totalsLine.FindStringSubmatch(line); m != nil {
			wantFiles, _ = strconv.Atoi(m[1])
			wantBytes, _ = strconv.ParseInt(m[2], 10, 64)
			continue
		}
		m := rowLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if m[2] == "-" {
			files++
		} else {
			n, _ := strconv.Atoi(m[2])
			files += n
		}
		b, _ := strconv.ParseInt(m[3], 10, 64)
		bytes += b
		if strings.HasSuffix(m[1], " smaller") {
			folded = m[1]
		}
	}
	if wantFiles == 0 || files != wantFiles || bytes != wantBytes || folded == "" {
		t.Fatalf("rows sum to %d files and %d B, the totals line says %d and %d B, folded %q:\n%s", files, bytes, wantFiles, wantBytes, folded, res.Stdout)
	}
}
