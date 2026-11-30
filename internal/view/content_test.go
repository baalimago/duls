package view_test

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/baalimago/duls/internal/activity"
	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/scan"
	"github.com/baalimago/duls/internal/tui"
	"github.com/baalimago/duls/internal/view"
)

func plainLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, stripANSI(line))
	}
	return out
}

// content is phase 3 of a tree of 1000 files and 10 MB.
func content() view.Content {
	return view.Content{
		Files: 1000, Bytes: 10_000_000,
		Inspect: &inspect.Result{
			Inspected: 990, Unreadable: 2, SkippedDirs: 1,
			Kinds: []inspect.KindFacts{
				{
					Kind: inspect.Image, Files: 600, Bytes: 8_000_000,
					Extensions: []inspect.Extension{{Ext: ".jpg", Files: 500}, {Ext: ".png", Files: 90}, {Ext: ".gif", Files: 5}, {Ext: ".bmp", Files: 5}},
					Pixels:     &inspect.Pixels{Decoded: 595, Min: inspect.Dimensions{Width: 16, Height: 16}, Max: inspect.Dimensions{Width: 4000, Height: 3000}},
				},
				{
					Kind: inspect.Archive, Files: 1, Bytes: 1_300_000, Extensions: []inspect.Extension{{Ext: ".zip", Files: 1}},
					Zip: &inspect.Zip{Archives: 1, Entries: 9114, Unpacked: 2_300_000_000},
				},
				{
					Kind: inspect.Text, Files: 380, Bytes: 650_000, Extensions: []inspect.Extension{{Ext: ".md", Files: 380}},
					Words: &inspect.Words{Files: 380, Words: 1_900_000}, Markdown: &inspect.Markdown{Files: 380, Links: 3880},
				},
				{
					Kind: inspect.Code, Files: 9, Bytes: 50_000, Extensions: []inspect.Extension{{Ext: ".go", Files: 9}},
					Go: &inspect.Go{Modules: 1, Packages: 3},
				},
			},
			Notes: []inspect.Note{
				{Kind: inspect.All, Quantity: 1_100_000, Unit: inspect.UnitBytes, What: "duplicated in 214 files", Where: []inspect.Location{{Path: "photos", Count: 900_000}, {Path: "notes", Count: 150_000}, {Path: "old", Count: 50_000}}},
				{Kind: inspect.Text, Quantity: 212, Unit: inspect.UnitNotes, What: "notes with no inbound link", Where: []inspect.Location{{Path: "notes/inbox", Count: 140}, {Path: "notes/people", Count: 72}}},
				{Kind: inspect.Code, Quantity: 1, Unit: inspect.UnitPackages, What: "Go packages without a test", Where: []inspect.Location{{Path: "cmd/tool", Count: 1}}},
			},
		},
		Activity: &activity.Result{
			Source: activity.SourceGit, Git: activity.GitOK, Commits: 14,
			Top: []activity.Ranked{{Path: "notes/plan.md", Churn: 1700, Commits: 4, Tests: -1}, {Path: "cmd/tool/main.go", Churn: 300, Commits: 2}},
		},
	}
}

// TestSectionsAtEachWidth pins phase 3's sections at 150, 80 and 40 columns:
// the bars in eighths over the walk's bytes, the details dropped below 80
// columns before anything is cut, and every line within the width.
func TestSectionsAtEachWidth(t *testing.T) {
	for _, tt := range []struct {
		width int
		want  []string
	}{
		{150, []string{
			"",
			"  inspected 990 of 1.0k · unreadable 2 · skipped dirs 1",
			"  image     ███████████████████▏      80%    600  .jpg .png .gif +1 · 16×16 to 4000×3000",
			"  archive   ███                       13%      1  .zip · 9.1k entries · 2.3 GB unpacked",
			"  text      █▌                         7%    380  .md · 1.9M words · 3.9k links",
			"  code      ▏                          1%      9  .go · 1 Go module · 3 packages",
			"  hot  notes/plan.md 1.7k · cmd/tool/main.go 300 (git, 14 commits)",
			"",
			"  all         1.1 MB  duplicated in 214 files     photos 900.0 kB · notes 150.0 kB · +1",
			"  text           212  notes with no inbound link  notes/inbox 140 · notes/people 72",
			"  code             1  Go packages without a test  cmd/tool 1",
		}},
		{80, []string{
			"",
			"  inspected 990 of 1.0k · unreadable 2 · skipped dirs 1",
			"  image     ██████████▍    80%    600  .jpg .png .gif +1 · 16×16 to 4000×3000",
			"  archive   █▋             13%      1  .zip · 9.1k entries · 2.3 GB unpacked",
			"  text      ▊               7%    380  .md · 1.9M words · 3.9k links",
			"  code      ▏               1%      9  .go · 1 Go module · 3 packages",
			"  hot  notes/plan.md 1.7k · cmd/tool/main.go 300 (git, 14 commits)",
			"",
			"  all         1.1 MB  duplicated in 214 files     photos 900.0 kB · notes 150.0…",
			"  text           212  notes with no inbound link  notes/inbox 140 · notes/peopl…",
			"  code             1  Go packages without a test  cmd/tool 1",
		}},
		{40, []string{
			"",
			"  inspected 990 of 1.0k · unreadable 2 …",
			"  image     ██████▍   80%    600  16×16…",
			"  archive   █         13%      1  9.1k …",
			"  text      ▌          7%    380  1.9M …",
			"  code      ▏          1%      9  1 Go …",
			"  hot  notes/plan.md … (git, 14 commits)",
			"",
			"  1.1 MB  duplicated in 214 files",
			"     212  notes with no inbound link",
			"       1  Go packages without a test",
		}},
	} {
		got := plainLines(view.New().Sections(content(), view.Options{Width: tt.width, Style: tui.New(tui.TrueColor)}))
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("width %d:\n%s\nwant\n%s", tt.width, strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
		}
		for _, line := range got {
			if n := utf8.RuneCountInString(line); n > tt.width {
				t.Errorf("width %d: line of %d runes: %q", tt.width, n, line)
			}
		}
	}
}

// TestSectionsStateExactBytesAndTheirSource proves -bytes reaches every size,
// a fallback ranking names its source and what became of git, a binary file's
// unknown churn is `?`, never 0, and a pass that never ran draws nothing.
func TestSectionsStateExactBytesAndTheirSource(t *testing.T) {
	c := content()
	c.Activity = &activity.Result{Source: activity.SourceSize, Git: activity.GitShallow, Top: []activity.Ranked{{Path: "big.iso", Bytes: 4_000_000_000, Churn: -1, Commits: -1, Tests: -1}}}
	got := strings.Join(plainLines(view.New().Sections(c, view.Options{Width: 150, Bytes: true})), "\n")
	for _, want := range []string{"2300000000 B unpacked", "  all       1100000 B  duplicated", "  text            212  notes", "hot  big.iso 4000000000 B (size, git shallow)"} {
		if !strings.Contains(got, want) {
			t.Errorf("sections =\n%s\nlack %q", got, want)
		}
	}
	c.Activity = &activity.Result{Source: activity.SourceMtime, Git: activity.GitNotRepo, Top: []activity.Ranked{{Path: "new.png", Churn: -1, Commits: -1, Tests: -1}}}
	if got := strings.Join(plainLines(view.New().Sections(c, view.Options{Width: 150})), "\n"); !strings.Contains(got, "hot  new.png (mtime)") {
		t.Errorf("sections =\n%s\nlack the mtime hot line", got)
	}
	c.Activity = &activity.Result{Source: activity.SourceGit, Git: activity.GitOK, Commits: 3, Top: []activity.Ranked{
		{Path: "a.md", Churn: 12, Commits: 1, Tests: -1}, {Path: "logo.png", Churn: -1, Commits: 3, Tests: -1},
	}}
	if got := strings.Join(plainLines(view.New().Sections(c, view.Options{Width: 150})), "\n"); !strings.Contains(got, "hot  a.md 12 · logo.png ? (git, 3 commits)") {
		t.Errorf("sections =\n%s\nlack the unknown churn of a binary file as ?", got)
	}
	if got := view.New().Sections(view.Content{}, view.Options{Width: 150}); got != nil {
		t.Errorf("sections without a pass = %q, want none", got)
	}
}

// TestPhaseLineStates pins the phase line in each state, its colours, and how
// it fits a narrow width: finished phases drop their times before a cut.
func TestPhaseLineStates(t *testing.T) {
	phases := []view.Phase{
		{Name: "walk", State: view.Done, Elapsed: 400 * time.Millisecond},
		{Name: "count", State: view.Done, Elapsed: 1100 * time.Millisecond, Flash: true},
		{Name: "inspect", State: view.Working, Elapsed: 3200 * time.Millisecond},
		{Name: "extra", State: view.Waiting},
	}
	styled := view.New().PhaseLine(phases, 4, view.Options{Width: 150, Style: tui.New(tui.TrueColor)})
	if !strings.Contains(styled, "\x1b[1m") || !strings.Contains(styled, "\x1b[38;2;80;200;230m⠼") {
		t.Fatalf("phase line = %q, want the flash in bold and the spinner in its hue", styled)
	}
	for _, tt := range []struct {
		width int
		want  string
	}{
		{150, "  ✓ walk 0.4s   ✓ count 1.1s   ⠼ inspect 3.2s   · extra"},
		{54, "  ✓ walk 0.4s  ✓ count 1.1s  ⠼ inspect 3.2s  · extra"},
		{40, "  ✓ walk ✓ count ⠼ inspect 3.2s · extra"},
	} {
		if got := stripANSI(view.New().PhaseLine(phases, 4, view.Options{Width: tt.width})); got != tt.want {
			t.Errorf("width %d: %q, want %q", tt.width, got, tt.want)
		}
	}
	cut := []view.Phase{
		{Name: "walk", State: view.Cut, Elapsed: 2 * time.Second, Cause: scan.StopDeadline, Limit: 2 * time.Second},
		{Name: "count", State: view.Cut, Elapsed: 0, Cause: scan.StopInterrupt},
		{Name: "inspect", State: view.Cut, Elapsed: time.Second, Cause: scan.StopDeadline},
		{Name: "extra", State: view.Skipped},
	}
	want := "  ◐ walk 2.0s · limit 2s   ◐ count <0.1s · interrupt   ◐ inspect 1.0s · deadline   – extra"
	if got := stripANSI(view.New().PhaseLine(cut, 0, view.Options{Width: 150})); got != want {
		t.Errorf("cut = %q, want %q", got, want)
	}
	if got := stripANSI(view.New().PhaseLine(cut, 0, view.Options{Width: 40})); utf8.RuneCountInString(got) > 40 || !strings.HasSuffix(got, "…") {
		t.Errorf("a phase line too long for 40 columns = %q, want it cut", got)
	}
}

func TestClock(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "<0.1s", 99 * time.Millisecond: "<0.1s", 100 * time.Millisecond: "0.1s", 1249 * time.Millisecond: "1.2s",
		1250 * time.Millisecond: "1.3s", 2750 * time.Millisecond: "2.8s", 99*time.Second + 940*time.Millisecond: "99.9s",
		99*time.Second + 960*time.Millisecond: "1m40s", 100 * time.Second: "1m40s", 61 * time.Minute: "61m00s",
	} {
		if got := view.Clock(d); got != want {
			t.Errorf("Clock(%v) = %q, want %q", d, got, want)
		}
	}
}
