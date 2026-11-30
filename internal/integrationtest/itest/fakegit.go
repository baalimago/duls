package itest

import (
	"os"
	"path/filepath"
	"testing"
)

// standDir holds the stand-in for git that Main writes before any scenario
// runs: executing a file that a parallel scenario is still writing fails with
// ETXTBSY, so no scenario writes an executable.
var standDir string

// standScript records its arguments in $FAKE_GIT_DIR and runs the snippet
// there for the subcommand it was given.
const standScript = `#!/bin/sh
for a in "$@"; do
  case "$a" in
  rev-parse|log) printf '%s\n' "$@" > "$FAKE_GIT_DIR/$a.args"; . "$FAKE_GIT_DIR/$a.sh"; exit 2 ;;
  esac
done
exit 2
`

func writeStand(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	standDir = dir
	return os.WriteFile(filepath.Join(dir, "git"), []byte(standScript), 0o755)
}

// FakeGit returns the environment that puts a stand-in for git first on PATH.
// It answers rev-parse and log by running the given shell snippets with
// /bin/sh, so a scenario controls every byte git prints.
func FakeGit(t *testing.T, revParse, log string) []string {
	t.Helper()
	dir := t.TempDir()
	for name, snippet := range map[string]string{"rev-parse.sh": revParse, "log.sh": log} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(snippet+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"PATH=" + standDir + string(os.PathListSeparator) + os.Getenv("PATH"), "FAKE_GIT_DIR=" + dir}
}
