package itest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// MainWithStandIn is a package's TestMain for unit tests that run a stand-in
// program: it writes script as the executable name in a fresh directory,
// sets *path to it, runs the tests, removes the directory and exits. The
// stand-in is written once, before any test forks, because executing a file
// a parallel test still holds open for writing fails with ETXTBSY.
func MainWithStandIn(m *testing.M, name, script string, path *string) {
	dir, err := os.MkdirTemp("", "duls-stand-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	*path = filepath.Join(dir, name)
	if err := os.WriteFile(*path, []byte(script), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
