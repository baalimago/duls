package activity

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/role"
)

func file(rel string, size int64, mod int64, source string) inspect.File {
	return inspect.File{Rel: rel, Size: size, Mod: time.Unix(mod, 0), Role: role.Of(rel), Source: source}
}

func touched(churn int64, commits ...int) *touch {
	return &touch{churn: churn, commits: commits}
}

// TestRankByGitCarriesTestsWithTheirSource proves the log ranks the files the
// walk saw by churn, then commits, then path: a test file's churn and commits
// count for the source it names, generated, vendored and unseen files never
// rank, and a file the log never touched is not hot.
func TestRankByGitCarriesTestsWithTheirSource(t *testing.T) {
	t.Parallel()
	files := []inspect.File{
		file("a.go", 10, 1, ""), file("a_test.go", 5, 1, "a.go"), file("a_more_test.go", 5, 1, "a.go"),
		file("b.go", 20, 2, ""), file("c.go", 30, 3, ""), file("d.go", 1, 4, ""),
		file("go.sum", 50, 5, ""), file("vendor/x/x.go", 50, 6, ""), file("quiet.go", 9, 7, ""),
		file("README.md", 3, 8, ""),
	}
	log := Log{Status: GitOK, history: history{commits: 4, bots: 2, mass: 1, files: map[string]*touch{
		"a.go": touched(3, 0), "a_test.go": touched(4, 0, 2), "b.go": touched(7, 1, 2, 3), "c.go": touched(7, 1),
		"d.go": touched(1, 3), "go.sum": touched(99, 0), "vendor/x/x.go": touched(99, 0), "gone.go": touched(99, 0),
	}}}
	files = append(files, file("notes.md", 2, 9, ""))
	log.history.files["notes.md"] = touched(1, 2)
	got := Rank(log, files)
	want := []Ranked{
		{Path: "b.go", Bytes: 20, Churn: 7, Commits: 3},
		{Path: "a.go", Bytes: 10, Churn: 7, Commits: 2, Tests: 2},
		{Path: "c.go", Bytes: 30, Churn: 7, Commits: 1},
		{Path: "d.go", Bytes: 1, Churn: 1, Commits: 1},
		{Path: "notes.md", Bytes: 2, Churn: 1, Commits: 1, Tests: -1},
	}
	if got.Source != SourceGit || got.Git != GitOK || got.Commits != 4 || got.SkippedBots != 2 || got.SkippedMass != 1 {
		t.Fatalf("result = %+v, want the log's counts", got)
	}
	if !reflect.DeepEqual(got.Top, want) || got.TopMore != 0 {
		t.Fatalf("top =\n%+v\nwant\n%+v", got.Top, want)
	}
	if want := []string{"README.md"}; !reflect.DeepEqual(got.Anchors, want) {
		t.Fatalf("anchors = %v, want %v", got.Anchors, want)
	}
	if want := []string{"b.go", "a.go", "c.go", "d.go", "notes.md", "README.md"}; !reflect.DeepEqual(got.Pool, want) {
		t.Fatalf("pool = %v, want %v", got.Pool, want)
	}
}

// TestRankPutsUnknownChurnAfterProvenChurn proves a file a binary change
// touched has unknown churn, never zero, keeps its commits, and ranks after
// every file with proven churn, by commits, then path.
func TestRankPutsUnknownChurnAfterProvenChurn(t *testing.T) {
	t.Parallel()
	files := []inspect.File{
		file("logo.png", 9, 1, ""), file("icon.png", 9, 1, ""), file("font.woff", 9, 1, ""),
		file("a.go", 1, 1, ""), file("a_test.go", 1, 1, "a.go"), file("b.md", 1, 1, ""),
	}
	binary := func(commits ...int) *touch { return &touch{binary: true, commits: commits} }
	log := Log{Status: GitOK, history: history{commits: 5, files: map[string]*touch{
		"logo.png": binary(0, 1, 2), "icon.png": binary(3), "font.woff": binary(4),
		"a.go": touched(0, 0), "a_test.go": binary(1), "b.md": touched(0, 2),
	}}}
	want := []Ranked{
		{Path: "b.md", Bytes: 1, Churn: 0, Commits: 1, Tests: -1},
		{Path: "logo.png", Bytes: 9, Churn: -1, Commits: 3, Tests: -1},
		{Path: "a.go", Bytes: 1, Churn: -1, Commits: 2, Tests: 1},
		{Path: "font.woff", Bytes: 9, Churn: -1, Commits: 1, Tests: -1},
		{Path: "icon.png", Bytes: 9, Churn: -1, Commits: 1, Tests: -1},
	}
	if got := Rank(log, files); !reflect.DeepEqual(got.Top, want) {
		t.Fatalf("top =\n%+v\nwant\n%+v", got.Top, want)
	}
}

// TestRankFallsBackToMtimeOrSize proves a log that ranks nothing leaves the
// ranking to the newest files, or to the largest when most files share one
// mtime second, with no churn stated.
func TestRankFallsBackToMtimeOrSize(t *testing.T) {
	t.Parallel()
	spread := []inspect.File{file("old.go", 100, 1, ""), file("new.go", 1, 9, ""), file("mid.go", 50, 5, ""), file("mid_test.go", 5, 99, "mid.go")}
	copied := []inspect.File{file("a.go", 1, 7, ""), file("b.go", 3, 7, ""), file("c.go", 2, 9, "")}
	for _, tt := range []struct {
		name   string
		log    Log
		files  []inspect.File
		source Source
		top    []string
	}{
		{"no repository, spread mtimes", Log{Status: GitNotRepo}, spread, SourceMtime, []string{"new.go", "mid.go", "old.go"}},
		{"a log that ranks nothing", Log{Status: GitOK, history: history{files: map[string]*touch{}}}, spread, SourceMtime, []string{"new.go", "mid.go", "old.go"}},
		{"a fresh copy", Log{Status: GitShallow}, copied, SourceSize, []string{"b.go", "c.go", "a.go"}},
		{"nothing at all", Log{Status: GitAbsent}, nil, SourceSize, nil},
	} {
		got := Rank(tt.log, tt.files)
		var top []string
		for _, r := range got.Top {
			top = append(top, r.Path)
			if r.Churn != -1 || r.Commits != -1 {
				t.Errorf("%s: %+v states churn without the log", tt.name, r)
			}
		}
		if got.Source != tt.source || !reflect.DeepEqual(top, tt.top) || got.Git != tt.log.Status {
			t.Errorf("%s: %v %v %v, want %v %v", tt.name, got.Source, got.Git, top, tt.source, tt.top)
		}
	}
}

// TestRankBoundsItsLists proves the top files and the anchors keep their
// bounds and count the rest, while the pool holds PoolFiles ranked files and
// every anchor, root anchors first.
func TestRankBoundsItsLists(t *testing.T) {
	t.Parallel()
	var files []inspect.File
	for i := range PoolFiles + 10 {
		files = append(files, file(fmt.Sprintf("f%03d.go", i), int64(i+1), int64(i), ""))
	}
	for _, rel := range []string{
		"main.go", "go.mod", "AGENTS.md", "README.md", "README.de.md", "Cargo.toml", "CLAUDE.md",
		"docs/index.md", "architecture/README.md", "cmd/tool/main.go", "cmd/a/main.go",
		"a/README.md", "c/go.mod", "d/main.go", "docs/deep/README.md", "cmd/tool/sub/main.go", "worklogs/x/README.md",
	} {
		files = append(files, file(rel, 1, 0, ""))
	}
	got := Rank(Log{Status: GitAbsent}, files)
	if len(got.Top) != TopFiles || got.TopMore != len(files)-TopFiles {
		t.Fatalf("top = %d and %d more, want %d and the rest", len(got.Top), got.TopMore, TopFiles)
	}
	want := []string{"README.de.md", "README.md", "AGENTS.md", "CLAUDE.md", "go.mod", "Cargo.toml", "main.go", "architecture/README.md"}
	if !reflect.DeepEqual(got.Anchors, want) || got.AnchorsMore != 3 {
		t.Fatalf("anchors = %v and %d more, want %v and 3: docs/index.md and the two cmd entry points", got.Anchors, got.AnchorsMore, want)
	}
	if len(got.Pool) != PoolFiles+11 || !slices.Contains(got.Pool, "cmd/tool/main.go") || slices.Contains(got.Pool, "worklogs/x/README.md") {
		t.Fatalf("pool = %d files, want %d ranked plus the 11 older anchors and nothing deeper", len(got.Pool), PoolFiles)
	}
}

func TestNamesOfStatusesAndSources(t *testing.T) {
	t.Parallel()
	for s, want := range map[Status]string{
		GitAbsent: "absent", GitNotRepo: "not-a-repo", GitShallow: "shallow", GitFailed: "failed", GitCut: "cut", GitOK: "ok", GitOK + 1: "status(6)",
	} {
		if got := s.String(); got != want {
			t.Errorf("Status(%d) = %q, want %q", s, got, want)
		}
	}
	for s, want := range map[Source]string{SourceGit: "git", SourceMtime: "mtime", SourceSize: "size", SourceSize + 1: "source(3)"} {
		if got := s.String(); got != want {
			t.Errorf("Source(%d) = %q, want %q", s, got, want)
		}
	}
}
