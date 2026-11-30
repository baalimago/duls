package cli_test

import (
	"fmt"
	"testing"

	"github.com/baalimago/duls/internal/integrationtest/itest"
)

// flatRoot is a root with nine files of its own, more than the six largest
// children the walk names, beside three directories.
func flatRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for i := 1; i <= 9; i++ {
		write(t, root, fmt.Sprintf("file%d.txt", i), i*3)
	}
	for name, files := range map[string]int{"big": 3, "mid": 2, "small": 1} {
		for j := range files {
			write(t, root, fmt.Sprintf("%s/f%d.txt", name, j), 20)
		}
	}
	return root
}

// TestScenarioTopLevelEntriesSumToTheTotals proves the document's top-level
// entries account for every file and byte of the totals: the root's files the
// walk kept no name for fold into the folded entry, counted in its more.
func TestScenarioTopLevelEntriesSumToTheTotals(t *testing.T) {
	t.Parallel()
	doc := decodeAgent(t, itest.Run(t, flatRoot(t), "-r", "0"))
	files, bytes := 0, int64(0)
	var folded *entry
	for i, e := range doc.Entries {
		if e.Depth > 0 {
			continue
		}
		switch e.Kind {
		case "file":
			files++
		case "folded":
			folded = &doc.Entries[i]
			files += e.Files
		default:
			files += e.Files
		}
		bytes += e.Bytes
	}
	if files != doc.Totals.Files || bytes != doc.Totals.Bytes {
		t.Fatalf("entries sum to %d files and %d bytes, want the totals' %d and %d: %+v", files, bytes, doc.Totals.Files, doc.Totals.Bytes, doc.Entries)
	}
	if folded == nil || folded.Name != fmt.Sprintf("+%d smaller", len(folded.Names)+folded.More) || folded.More == 0 {
		t.Fatalf("folded = %+v, want the unnamed root files counted in more and in its name", folded)
	}
}
