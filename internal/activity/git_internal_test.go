package activity

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baalimago/duls/internal/integrationtest/itest"

	"github.com/baalimago/duls/internal/scan"
)

// stand is the one stand-in for git, written by TestMain before any test
// runs: executing a file a parallel test is still writing fails with ETXTBSY.
// It records its arguments and environment in $FAKE_GIT_DIR and runs the
// snippet there for the subcommand it was given.
var stand string

const standScript = `#!/bin/sh
for a in "$@"; do
  case "$a" in
  rev-parse|log) printf '%s\n' "$@" > "$FAKE_GIT_DIR/$a.args"; env > "$FAKE_GIT_DIR/env"; . "$FAKE_GIT_DIR/$a.sh"; exit 2 ;;
  esac
done
exit 2
`

func TestMain(m *testing.M) { itest.MainWithStandIn(m, "git", standScript, &stand) }

// fakeGit answers rev-parse and log with the given shell snippets, and returns
// the options that run the stand-in and the directory it records into.
func fakeGit(t *testing.T, revParse, log string) (Options, string) {
	t.Helper()
	dir := t.TempDir()
	for name, snippet := range map[string]string{"rev-parse.sh": revParse, "log.sh": log} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(snippet+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Options{Git: stand, Env: []string{"FAKE_GIT_DIR=" + dir, "PATH=" + os.Getenv("PATH")}}, dir
}

// canned writes content to a file and returns a snippet that prints it.
func canned(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return "cat '" + path + "'; exit 0"
}

// TestReadNamesWhatBecameOfGit proves every way git can answer is a status,
// never a failure of the run, and only a whole log is kept.
func TestReadNamesWhatBecameOfGit(t *testing.T) {
	t.Parallel()
	inTree := canned(t, "true\nfalse\nsub/\n")
	log := canned(t, logOf([]string{"Ann", "3\t1\tsub/a.go", "2\t2\tother/b.go"}))
	for _, tt := range []struct {
		name     string
		revParse string
		log      string
		want     Status
	}{
		{"a work tree", inTree, log, GitOK},
		{"not a repository", "echo 'fatal: not a git repository (or any of the parent directories): .git' >&2; exit 128", log, GitNotRepo},
		{"inside the git directory", canned(t, "false\nfalse\n\n"), log, GitNotRepo},
		{"a shallow clone", canned(t, "true\ntrue\n\n"), log, GitShallow},
		{"dubious ownership", "echo 'fatal: detected dubious ownership in repository' >&2; exit 128", log, GitFailed},
		{"a git older than --no-lazy-fetch", "echo 'unknown option: --no-lazy-fetch' >&2; exit 129", log, GitFailed},
		{"a short answer", canned(t, "true\n"), log, GitFailed},
		{"a failing log", inTree, "exit 1", GitFailed},
		{"an unreadable log", inTree, canned(t, "garbage\x00"), GitFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts, _ := fakeGit(t, tt.revParse, tt.log)
			got := Read(context.Background(), t.TempDir(), opts)
			if got.Status != tt.want || got.Stopped != scan.StopNone {
				t.Fatalf("Read = %v (%v), want %v", got.Status, got.Stopped, tt.want)
			}
			if tt.want == GitOK && (got.history.commits != 1 || len(got.history.files) != 1 || got.history.files["a.go"].churn != 4) {
				t.Fatalf("history = %+v, want a.go's 4 lines below the prefix", got.history)
			}
		})
	}
	if got := Read(context.Background(), t.TempDir(), Options{Git: filepath.Join(t.TempDir(), "git")}); got.Status != GitAbsent {
		t.Fatalf("a missing binary = %v, want absent", got.Status)
	}
}

// TestReadRunsGitSafely proves the invocation reads only: no pager, no
// external diff, no textconv, no fsmonitor, no signature program, no mailmap,
// no lazy fetch (the global flag before the subcommand, and the variable), no
// transport at all, no lock, no prompt, the C locale, and no variable that
// points git at another repository or loosens what this list sets.
func TestReadRunsGitSafely(t *testing.T) {
	t.Parallel()
	opts, dir := fakeGit(t, canned(t, "true\nfalse\n\n"), canned(t, ""))
	root := t.TempDir()
	opts.Env = append(opts.Env, "GIT_DIR=/elsewhere", "PAGER=less", "LANG=de_DE.UTF-8", "KEEP=1",
		"GIT_ALLOW_PROTOCOL=file:ext", "GIT_NO_LAZY_FETCH=0")
	if got := Read(context.Background(), root, opts); got.Status != GitOK {
		t.Fatalf("Read = %v, want ok", got.Status)
	}
	global := []string{
		"-C\n" + root + "\n", "--no-pager\n", "--no-lazy-fetch\n", "core.quotepath=off\n", "core.fsmonitor=false\n",
		"log.showSignature=false\n", "diff.relative=false\n",
	}
	for sub, wants := range map[string][]string{
		"rev-parse": global,
		"log": append(global, "\nlog\n", "--numstat\n", "-z\n", "--no-merges\n", "--no-renames\n", "--no-ext-diff\n",
			"--no-textconv\n", "--no-mailmap\n", "--diff-algorithm=myers\n", "--format=%x01%H%x00%an\n", "-n\n1000\n", "--\n.\n"),
	} {
		raw, err := os.ReadFile(filepath.Join(dir, sub+".args"))
		if err != nil {
			t.Fatal(err)
		}
		args := string(raw)
		for _, want := range wants {
			if !strings.Contains(args, want) {
				t.Errorf("git %s args = %q, want %q", sub, args, want)
			}
		}
		if strings.Index(args, "--no-lazy-fetch\n") > strings.Index(args, "\n"+sub+"\n") {
			t.Errorf("git %s args = %q, want --no-lazy-fetch before the subcommand", sub, args)
		}
	}
	vars, err := os.ReadFile(filepath.Join(dir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none", "LC_ALL=C", "KEEP=1"} {
		if !strings.Contains(string(vars), want+"\n") {
			t.Errorf("git env lacks %s", want)
		}
	}
	for _, gone := range []string{"GIT_DIR=", "PAGER=", "LANG=", "GIT_ALLOW_PROTOCOL=file:ext", "GIT_NO_LAZY_FETCH=0"} {
		if strings.Contains("\n"+string(vars), "\n"+gone) {
			t.Errorf("git env holds %s", gone)
		}
	}
}

// TestReadKeepsAPrefixWithANewline proves rev-parse's answer is read as three
// fields, so a root whose path below the work tree holds a newline keeps it.
func TestReadKeepsAPrefixWithANewline(t *testing.T) {
	t.Parallel()
	opts, _ := fakeGit(t, canned(t, "true\nfalse\nsub\ndir/\n"), canned(t, logOf([]string{"Ann", "3\t1\tsub\ndir/a.go", "1\t1\tsub/b.go"})))
	got := Read(context.Background(), t.TempDir(), opts)
	if got.Status != GitOK || len(got.history.files) != 1 || got.history.files["a.go"] == nil {
		t.Fatalf("Read = %v, files %+v; want a.go below the prefix \"sub\\ndir/\"", got.Status, got.history.files)
	}
}

// TestReadCapsGit proves git has its own cap whatever the run's deadline: a
// git that blocks, as on a FIFO named .gitattributes, is killed at the cap
// and its log is cut with no cause, since the run itself was not cut. The cap
// is the reader's own timer around a real process, which no event reaches,
// so the test runs on real time with a 50 ms cap; a git killed before or
// after it starts is cut the same way.
func TestReadCapsGit(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ revParse, log string }{
		"rev-parse": {"exec sleep 30", "exit 1"},
		"log":       {canned(t, "true\nfalse\n\n"), "exec sleep 30"},
	} {
		opts, _ := fakeGit(t, tt.revParse, tt.log)
		opts.Cap = 50 * time.Millisecond
		start := time.Now()
		got := Read(context.Background(), t.TempDir(), opts)
		if got.Status != GitCut || got.Stopped != scan.StopNone || time.Since(start) > 5*time.Second {
			t.Fatalf("%s: Read = %v (%v) after %v, want cut by the cap at once", name, got.Status, got.Stopped, time.Since(start))
		}
	}
	if Cap != 60*time.Second {
		t.Fatalf("Cap = %v, want the documented 60s", Cap)
	}
}

// TestReadDropsACutLog proves a git the context ends is killed at once, its
// output is dropped, and the cause is named. The log is cut on an event: the
// stand-in git writes to a FIFO when its log starts, and the test then ends
// the context as a spent deadline.
func TestReadDropsACutLog(t *testing.T) {
	t.Parallel()
	started, running := itest.Started(t)
	opts, _ := fakeGit(t, canned(t, "true\nfalse\n\n"), started+"exec sleep 30")
	ctx := itest.NewCut(context.DeadlineExceeded)
	go func() {
		select {
		case <-running:
			ctx.End()
		case <-t.Context().Done():
		}
	}()
	start := time.Now()
	got := Read(ctx, t.TempDir(), opts)
	if got.Status != GitCut || got.Stopped != scan.StopDeadline || time.Since(start) > 5*time.Second {
		t.Fatalf("Read = %v (%v) after %v, want cut by the deadline at once", got.Status, got.Stopped, time.Since(start))
	}
	interrupted, stop := context.WithCancel(context.Background())
	stop()
	if got := Read(interrupted, t.TempDir(), opts); got.Status != GitCut || got.Stopped != scan.StopInterrupt {
		t.Fatalf("Read = %v (%v), want cut by the interrupt", got.Status, got.Stopped)
	}
}
