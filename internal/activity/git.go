package activity

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/baalimago/duls/internal/scan"
)

// Log is what git proved about the root's recent history: the status of the
// run, and for an ok status the commits kept and skipped and each file's
// churn. Stopped names the cause when the run's context cut git; a git cut by
// its own Cap is cut with no cause, because the run was not.
type Log struct {
	Status  Status
	Stopped scan.Stop
	history history
}

// Options name the git binary, looked up on the process PATH, the environment
// git inherits, as the run reads it (a nil Env passes no variable), and the
// most time git may take, whatever the run's deadline; 0 is Cap.
type Options struct {
	Git string
	Env []string
	Cap time.Duration
}

// The git invocation's constants (architecture/activity.md).
const (
	// Window is the number of commits the log reads, newest first.
	Window = 1000
	// MassFiles is the most files below the root a kept commit touches; a
	// commit that touches more is a mass change and is skipped.
	MassFiles = 100
	// Cap is the most time git may take, independent of the run's deadline:
	// a FIFO named .gitattributes in the work tree blocks git's open forever,
	// and a run without a deadline must still end.
	Cap = 60 * time.Second
	// waitDelay bounds how long a cut git may hold its pipes open.
	waitDelay = 100 * time.Millisecond
	// stderrCap bounds what is kept of git's stderr.
	stderrCap = 4 << 10
)

// safety is the configuration every git call runs with: no program a
// repository configures runs, nothing is paged or coloured, and the output is
// the same on every machine (architecture/activity.md).
var safety = []string{
	"--no-pager",
	"--no-lazy-fetch",
	"-c", "core.quotepath=off",
	"-c", "core.fsmonitor=false",
	"-c", "log.showSignature=false",
	"-c", "diff.relative=false",
	"-c", "color.ui=false",
}

// Read runs git read-only on root under ctx: rev-parse first, to learn
// whether root is in a work tree that is not shallow and its prefix there,
// then the log of the last Window commits that touch root. It never fails: a
// git that is absent, refuses the repository, or exits non-zero is a status,
// and a git the context cut is killed and its partial output dropped.
func Read(ctx context.Context, root string, opts Options) Log {
	if opts.Git == "" {
		opts.Git = "git"
	}
	if opts.Cap <= 0 {
		opts.Cap = Cap
	}
	if _, err := exec.LookPath(opts.Git); err != nil {
		return Log{Status: GitAbsent}
	}
	capped, cancel := context.WithTimeout(ctx, opts.Cap)
	defer cancel()
	out, stderr, err := run(capped, root, opts, nil, "rev-parse", "--is-inside-work-tree", "--is-shallow-repository", "--show-prefix")
	if cut, ok := cutOf(ctx, capped); ok {
		return cut
	}
	if err != nil {
		if bytes.Contains(stderr, []byte("not a git repository")) {
			return Log{Status: GitNotRepo}
		}
		return Log{Status: GitFailed}
	}
	// Three fields: the last, the prefix, may itself hold a newline.
	fields := strings.SplitN(strings.TrimSuffix(string(out), "\n"), "\n", 3)
	switch {
	case len(fields) < 3:
		return Log{Status: GitFailed}
	case fields[0] != "true":
		return Log{Status: GitNotRepo}
	case fields[1] != "false":
		return Log{Status: GitShallow}
	}
	prefix := fields[2]
	var h history
	var parseErr error
	_, _, err = run(capped, root, opts, func(r io.Reader) { h, parseErr = parse(r, prefix) },
		"log", "--numstat", "-z", "--no-merges", "--no-renames", "--no-ext-diff", "--no-textconv",
		"--no-mailmap", "--no-color", "--diff-algorithm=myers", "--format=%x01%H%x00%an",
		"-n", strconv.Itoa(Window), "--", ".")
	if cut, ok := cutOf(ctx, capped); ok {
		return cut
	}
	if err != nil || parseErr != nil {
		return Log{Status: GitFailed}
	}
	return Log{Status: GitOK, history: h}
}

// cutOf reports a git that was cut: by the run's context, with its cause, or
// by its own cap, with none.
func cutOf(run, capped context.Context) (Log, bool) {
	if stop := scan.StopOf(run); stop != scan.StopNone {
		return Log{Status: GitCut, Stopped: stop}, true
	}
	if capped.Err() != nil {
		return Log{Status: GitCut}, true
	}
	return Log{}, false
}

// run runs one git call in root and returns its stdout, unless stream reads
// it as it arrives, and the head of its stderr. The context kills git, and
// waitDelay bounds how long a killed git may keep its pipes.
func run(ctx context.Context, root string, opts Options, stream func(io.Reader), args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, opts.Git, append(append([]string{"-C", root}, safety...), args...)...)
	cmd.Env = environ(opts.Env)
	cmd.WaitDelay = waitDelay
	stderr := &capped{max: stderrCap}
	cmd.Stderr = stderr
	var stdout bytes.Buffer
	if stream == nil {
		cmd.Stdout = &stdout
		err := cmd.Run()
		return stdout.Bytes(), stderr.buf.Bytes(), err
	}
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	if err := cmd.Start(); err != nil {
		return nil, stderr.buf.Bytes(), err
	}
	waited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		_ = pw.CloseWithError(err)
		waited <- err
	}()
	stream(pr)
	_ = pr.CloseWithError(errors.New("activity: the log is read"))
	return nil, stderr.buf.Bytes(), <-waited
}

// environ is the environment git runs in: the run's environment without the
// variables that point git at another repository or that this list sets,
// plus no optional locks, no prompt, no lazy fetch from a promisor remote, no
// transport at all (GIT_ALLOW_PROTOCOL=none refuses every protocol on every
// git version), and the C locale, so its messages are the ones Read
// recognises.
func environ(env []string) []string {
	out := make([]string, 0, len(env)+4)
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
			"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE",
			"GIT_EXTERNAL_DIFF", "GIT_PAGER", "PAGER", "LC_ALL", "LANG", "LANGUAGE",
			"GIT_ALLOW_PROTOCOL", "GIT_NO_LAZY_FETCH", "GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT":
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1",
		"GIT_ALLOW_PROTOCOL=none", "LC_ALL=C")
}

// capped keeps the first max bytes written to it and drops the rest.
type capped struct {
	buf bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
