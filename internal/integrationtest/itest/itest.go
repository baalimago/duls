// Package itest is the black-box toolkit of the duls scenarios: it builds
// the released binary once and runs it as a real process, so a scenario
// sees only events in and events out.
package itest

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

var binary string

// cacheHome is the store root every scenario gets unless it names its own, so a
// run never writes the real user's cache.
var cacheHome string

// Main builds the binary and, at the same time, writes the settled trees,
// then runs the package's scenarios; a scenario that takes a settled tree
// waits out the rest of the store's settle window in Settled, while the
// others run (architecture/testing.md).
func Main(m *testing.M, trees ...Tree) {
	os.Exit(run(m, trees))
}

func run(m *testing.M, trees []Tree) int {
	flag.Parse()
	dir, err := os.MkdirTemp("", "duls-itest-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "itest: create the build directory: %v\n", err)
		return 1
	}
	defer os.RemoveAll(dir)
	if cacheHome, err = os.MkdirTemp("", "duls-itest-cache-"); err != nil {
		fmt.Fprintf(os.Stderr, "itest: create the cache directory: %v\n", err)
		return 1
	}
	defer os.RemoveAll(cacheHome)
	written := make(chan error, 1)
	go func() {
		var err error
		settledTrees, err = writeTrees(filepath.Join(dir, "trees"), trees, runs())
		treesWritten = time.Now()
		written <- err
	}()
	binary = filepath.Join(dir, "duls")
	build := exec.Command("go", "build", "-trimpath", "-o", binary, ".")
	build.Dir = repoRoot()
	out, buildErr := build.CombinedOutput()
	if err := <-written; err != nil {
		fmt.Fprintf(os.Stderr, "itest: write the settled trees: %v\n", err)
		return 1
	}
	if buildErr != nil {
		fmt.Fprintf(os.Stderr, "itest: build duls: %v\n%s", buildErr, out)
		return 1
	}
	if err := writeStand(filepath.Join(dir, "stand")); err != nil {
		fmt.Fprintf(os.Stderr, "itest: write the stand-in: %v\n", err)
		return 1
	}
	return m.Run()
}

// repoRoot is the module root above this package.
func repoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

// Result is one finished process: its exit code and both streams.
type Result struct {
	Code   int
	Stdout string
	Stderr string
}

// Run runs duls in dir with the sanitized environment.
func Run(t *testing.T, dir string, args ...string) Result {
	t.Helper()
	return RunEnv(t, dir, nil, args...)
}

// RunEnv runs duls in dir with env over the sanitized environment.
func RunEnv(t *testing.T, dir string, env []string, args ...string) Result {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Env = Env(env...)
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run duls %v: %v", args, err)
	}
	return Result{Code: code, Stdout: out.String(), Stderr: errOut.String()}
}

// Env is a deterministic environment: no inherited colour setting, and
// true colour announced so a terminal scenario proves the 24-bit palette.
func Env(extra ...string) []string {
	base := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"NO_COLOR=",
		"COLORTERM=truecolor",
	}
	if cacheHome != "" {
		base = append(base, "XDG_CACHE_HOME="+cacheHome)
	}
	return override(base, extra)
}

// override drops a base entry whose key extra names, so a scenario can replace
// any variable the harness sets.
func override(base, extra []string) []string {
	named := make(map[string]bool, len(extra))
	for _, kv := range extra {
		named[keyOf(kv)] = true
	}
	out := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		if !named[keyOf(kv)] {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}

func keyOf(kv string) string {
	if before, _, ok := strings.Cut(kv, "="); ok {
		return before
	}
	return kv
}

// ANSIEscapeRE matches one ANSI SGR escape sequence.
var ANSIEscapeRE = regexp.MustCompile("\x1b\\[[0-9;]*m")

// StripANSI removes every ANSI SGR escape sequence from s.
func StripANSI(s string) string { return ANSIEscapeRE.ReplaceAllString(s, "") }

// Layout turns a visual answer into the size view a scenario asserts: the
// report as Report gives it, without the phase line, the strip and the blank
// line after it, and without phase 3's sections, which follow the view after
// a blank line. The result carries one trailing newline when it holds a line.
func Layout(styled string) string {
	lines := reportLines(styled)
	if len(lines) == 0 {
		return ""
	}
	lines = lines[1:]
	if len(lines) > 1 && strings.HasPrefix(lines[0], "█") && lines[1] == "" {
		lines = lines[2:]
	}
	for i, line := range lines {
		if line == "" {
			lines = lines[:i]
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// Report turns a visual answer into the whole report as text: the frame's
// last erase ends the run's frame, every escape sequence is removed, every row
// box becomes the two-column margin it occupies, and every elapsed time on the
// phase line becomes `#s`, so a scenario can pin the layout. The result
// carries one trailing newline when it holds a line.
func Report(styled string) string {
	lines := reportLines(styled)
	if len(lines) == 0 {
		return ""
	}
	lines[0] = ClockRE.ReplaceAllString(lines[0], "#s")
	return strings.Join(lines, "\n") + "\n"
}

// ClockRE matches one elapsed time of the phase line: `<0.1s`, `1.2s` or
// `1m05s`.
var ClockRE = regexp.MustCompile(`<?\d+(\.\d|m\d\d)?s\b`)

// EraseEnd closes the frame's final erase: the last line cleared, then the
// screen below the block's top (architecture/frame.md).
const EraseEnd = "\x1b[2K\x1b[J"

// AfterErase splits a visual run's stream at the frame's final erase: the
// frames before it and the answer after it. A run that drew no frame is all
// answer, and erased is false.
func AfterErase(stream string) (frames, answer string, erased bool) {
	cut := strings.LastIndex(stream, EraseEnd)
	if cut < 0 {
		return "", stream, false
	}
	return stream[:cut], stream[cut+len(EraseEnd):], true
}

func reportLines(styled string) []string {
	_, styled, _ = AfterErase(styled)
	text := strings.TrimSuffix(StripANSI(styled), "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.Replace(line, "  ■ ", "  ", 1)
	}
	return lines
}
