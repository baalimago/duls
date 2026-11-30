//go:build linux

package itest

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// RunInterrupted runs duls with piped streams and sends it one SIGINT as soon
// as it holds a file below watch open: reading content proves the run is
// under way and its handler installed, with no timing guess.
func RunInterrupted(t *testing.T, dir, watch string, args ...string) Result {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Env = Env()
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		t.Fatalf("start duls: %v", err)
	}
	if !holdsOpen(cmd.Process.Pid, watch, 10*time.Second) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("duls never opened a file below %s", watch)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("interrupt duls: %v", err)
	}
	err := cmd.Wait()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("wait for duls: %v", err)
	}
	return Result{Code: code, Stdout: out.String(), Stderr: errOut.String()}
}

// holdsOpen polls the process's descriptors until one names a regular file
// below dir; a directory the walk lists does not count.
func holdsOpen(pid int, dir string, limit time.Duration) bool {
	fds := filepath.Join("/proc", strconv.Itoa(pid), "fd")
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	prefix := filepath.Clean(dir) + string(filepath.Separator)
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		entries, err := os.ReadDir(fds)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			target, err := os.Readlink(filepath.Join(fds, entry.Name()))
			if err != nil || !strings.HasPrefix(target, prefix) {
				continue
			}
			if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() {
				return true
			}
		}
	}
	return false
}
