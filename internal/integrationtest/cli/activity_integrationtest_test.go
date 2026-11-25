package cli_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baalimago/duls/internal/integrationtest/itest"
)

// activityDoc is what a scenario reads of what is hot.
type activityDoc struct {
	Source      string `json:"source"`
	Git         string `json:"git"`
	Commits     *int   `json:"commits"`
	SkippedBots *int   `json:"skippedBots"`
	SkippedMass *int   `json:"skippedMass"`
	Files       []struct {
		Path    string `json:"path"`
		Bytes   int64  `json:"bytes"`
		Churn   *int64 `json:"churn"`
		Commits *int   `json:"commits"`
		Tests   *int   `json:"tests"`
	} `json:"files"`
	FilesMore   int      `json:"filesMore"`
	Anchors     []string `json:"anchors"`
	AnchorsMore int      `json:"anchorsMore"`
}

// hot returns the document's activity, or fails.
func hot(t *testing.T, doc document) activityDoc {
	t.Helper()
	if doc.Inspect == nil || doc.Inspect.Activity == nil {
		t.Fatalf("the document states no activity: %+v", doc.Inspect)
	}
	return *doc.Inspect.Activity
}

// numstat is git log --numstat -z output in duls's format: each commit is its
// author, then its entries.
func numstat(commits ...[]string) string {
	var b strings.Builder
	for i, c := range commits {
		fmt.Fprintf(&b, "\x01%040d\x00%s\x00\n%s\x00", i, c[0], strings.Join(c[1:], "\x00"))
	}
	return b.String()
}

// cat is a snippet that prints content written to a file outside the root.
func cat(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out")
	writeRaw(t, filepath.Dir(path), "out", content)
	return "cat '" + path + "'; exit 0"
}

func activityTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeRaw(t, root, "README.md", "readme\n")
	writeRaw(t, root, "go.mod", "module x\n")
	writeRaw(t, root, "go.sum", "sum\n")
	writeRaw(t, root, "src/a.go", "package src\n")
	writeRaw(t, root, "src/a_test.go", "package src\n\n")
	writeRaw(t, root, "src/b.go", "package src\n\n\n")
	writeRaw(t, root, "vendor/v/v.go", "package v\n")
	return root
}

// TestScenarioActivityRanksTheLog proves the log ranks the files the walk saw
// by lines changed: a bot's commit and a mass commit are counted and skipped,
// a test file's churn travels with its source, generated, vendored and deleted
// files never rank, and the anchors are listed.
func TestScenarioActivityRanksTheLog(t *testing.T) {
	t.Parallel()
	root := activityTree(t)
	mass := []string{"Ann"}
	for i := range 101 {
		mass = append(mass, "1\t0\tsrc/m"+strings.Repeat("x", i)+".go")
	}
	log := numstat(
		[]string{"Ann", "3\t1\tsrc/a.go", "2\t0\tsrc/a_test.go", "1\t1\tREADME.md", "9\t9\tgo.sum", "9\t9\tvendor/v/v.go", "50\t50\tsrc/deleted.go"},
		[]string{"Bob", "1\t0\tsrc/b.go", "1\t1\tsrc/a_test.go"},
		[]string{"dependabot[bot]", "99\t99\tsrc/b.go"},
		mass,
	)
	env := itest.FakeGit(t, cat(t, "true\nfalse\n\n"), cat(t, log))
	act := hot(t, decodeAgent(t, itest.RunEnv(t, root, env, "-r", "0")))
	if act.Source != "git" || act.Git != "ok" || *act.Commits != 2 || *act.SkippedBots != 1 || *act.SkippedMass != 1 {
		t.Fatalf("activity = %+v, want the log's 2 kept commits, 1 bot and 1 mass skipped", act)
	}
	var top []string
	for _, f := range act.Files {
		tests := "null"
		if f.Tests != nil {
			tests = strconv.Itoa(*f.Tests)
		}
		top = append(top, f.Path+" "+strconv.FormatInt(*f.Churn, 10)+" "+strconv.Itoa(*f.Commits)+" "+tests)
	}
	if want := []string{"src/a.go 8 2 1", "README.md 2 1 null", "src/b.go 1 1 0"}; !reflect.DeepEqual(top, want) || act.FilesMore != 0 {
		t.Fatalf("files = %q, want %q", top, want)
	}
	if want := []string{"README.md", "go.mod"}; !reflect.DeepEqual(act.Anchors, want) {
		t.Fatalf("anchors = %v, want %v", act.Anchors, want)
	}
}

// TestScenarioActivityFallsBack proves every way git cannot rank is a stated
// fact and never a failure: a shallow clone, a refused repository, no git at
// all, and a git the deadline cuts, which is killed and leaves the ranking to
// the files' mtimes or sizes.
func TestScenarioActivityFallsBack(t *testing.T) {
	t.Parallel()
	empty := t.TempDir()
	for _, tt := range []struct {
		name string
		env  func(t *testing.T) []string
		args []string
		git  string
	}{
		{"a shallow clone", func(t *testing.T) []string { return itest.FakeGit(t, cat(t, "true\ntrue\n\n"), "exit 1") }, nil, "shallow"},
		{"a refused repository", func(t *testing.T) []string {
			return itest.FakeGit(t, "echo 'fatal: detected dubious ownership in repository' >&2; exit 128", "exit 1")
		}, nil, "failed"},
		{"no git", func(*testing.T) []string { return []string{"PATH=" + empty} }, nil, "absent"},
		{"a git the deadline cuts", func(t *testing.T) []string { return itest.FakeGit(t, cat(t, "true\nfalse\n\n"), "exec sleep 30") }, []string{"-t", "250ms"}, "cut"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			res := itest.RunEnv(t, activityTree(t), tt.env(t), append([]string{"-r", "0"}, tt.args...)...)
			doc := decodeAgent(t, res)
			act := hot(t, doc)
			if act.Git != tt.git || act.Source == "git" || act.Commits != nil || len(act.Files) == 0 || act.Files[0].Churn != nil {
				t.Fatalf("activity = %+v, want git %s, a fallback ranking and no commit count", act, tt.git)
			}
			if tt.git == "cut" && (doc.Accounting.Stopped != "inspect" || doc.Accounting.Cause != "deadline" || time.Since(start) > 10*time.Second) {
				t.Fatalf("accounting = %+v after %v, want phase 3 cut by its deadline and git killed", doc.Accounting, time.Since(start))
			}
		})
	}
}

// git runs the real git in dir for a scenario that builds a repository, with
// no user or system configuration, so the user's settings cannot change it.
func git(t *testing.T, dir string, env []string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Ann", "GIT_AUTHOR_EMAIL=ann@example.com", "GIT_COMMITTER_NAME=Ann",
		"GIT_COMMITTER_EMAIL=ann@example.com", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
	}, env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// TestScenarioActivityReadsARealRepository proves the invocation against the
// real git: its output parses, a bot's commit is skipped, the churn is what the
// commits changed, and none of the programs the repository configures runs.
// It skips when git is not installed, the one capability skip besides the
// pseudo-terminal (architecture/testing.md).
func TestScenarioActivityReadsARealRepository(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git is required: %v", err)
	}
	root := t.TempDir()
	traps := t.TempDir()
	trap := filepath.Join(traps, "trap.sh")
	writeRaw(t, traps, "trap.sh", "#!/bin/sh\ntouch '"+filepath.Join(traps, "ran")+"'\nexit 0\n")
	if err := os.Chmod(trap, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, root, nil, "init", "-q")
	writeRaw(t, root, ".gitattributes", "*.go diff=evil\n")
	writeRaw(t, root, "a.go", "package a\n\nfunc a() {}\n")
	writeRaw(t, root, "a_test.go", "package a\n\n")
	writeRaw(t, root, "README.md", "a\n")
	git(t, root, nil, "add", ".")
	git(t, root, nil, "commit", "-q", "-m", "one")
	writeRaw(t, root, "a.go", "package a\n\nfunc b() {}\nfunc c() {}\n")
	git(t, root, nil, "commit", "-q", "-am", "two")
	writeRaw(t, root, "b.go", "package a\n")
	git(t, root, nil, "add", "b.go")
	git(t, root, []string{"GIT_AUTHOR_NAME=renovate[bot]"}, "commit", "-q", "-m", "bot")
	// The traps go in last: the commits above would run the fsmonitor one.
	for key, value := range map[string]string{
		"diff.external": trap, "diff.evil.textconv": trap, "core.fsmonitor": trap, "core.pager": trap,
		"gpg.program": trap, "log.showSignature": "true", "diff.relative": "true",
	} {
		git(t, root, nil, "config", key, value)
	}

	act := hot(t, decodeAgent(t, itest.Run(t, root, "-r", "0")))
	if act.Source != "git" || act.Git != "ok" || *act.Commits != 2 || *act.SkippedBots != 1 {
		t.Fatalf("activity = %+v, want git with 2 kept commits and 1 bot", act)
	}
	if f := act.Files[0]; f.Path != "a.go" || *f.Churn != 8 || *f.Commits != 2 || f.Tests == nil || *f.Tests != 1 {
		t.Fatalf("top = %+v, want a.go with its test: 3+2 lines, then 2+1", f)
	}
	for _, f := range act.Files {
		if f.Path == "b.go" {
			t.Fatalf("files = %+v, want b.go unranked: only a bot changed it", act.Files)
		}
	}
	if _, err := os.Stat(filepath.Join(traps, "ran")); err == nil {
		t.Fatal("a program the repository configures ran")
	}
	if doc := decodeAgent(t, itest.Run(t, t.TempDir(), "-r", "0")); hot(t, doc).Git != "not-a-repo" {
		t.Fatalf("a plain directory: git = %q, want not-a-repo", hot(t, doc).Git)
	}
}
