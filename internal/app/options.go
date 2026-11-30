// Package app is the process body of duls: it resolves the requested
// directory, scans it, and renders its size view.
package app

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/baalimago/duls/internal/tui"
)

// Options are the streams and the environment a command runs over. A nil
// stream takes the process stream; a nil Env reads no variable.
type Options struct {
	Stdout io.Writer
	Stderr io.Writer
	Env    []string
	Cwd    string
	// Style is the test seam for the colour depth of a visual answer; nil
	// reads COLORTERM from Env.
	Style func() tui.Style
	// Form is the test seam for the answer's encoding; nil detects on the
	// stream the answer goes to.
	Form func(io.Writer) tui.Form
	// Width is the test seam for the view's width; nil asks the stream.
	Width func(io.Writer) int
	// Height is the test seam for the terminal's rows; nil asks the stream.
	Height func(io.Writer) int
	// Now is the test seam for the clock of the phase line and the frame;
	// nil is the wall clock.
	Now func() time.Time
	// Lstat is the test seam for the walk's stat, through which a test
	// injects a failing disk's EIO; nil is os.Lstat.
	Lstat func(string) (fs.FileInfo, error)
}

// Out is the view's stream: Stdout, or the process stdout when unset.
func (o Options) Out() io.Writer {
	if o.Stdout != nil {
		return o.Stdout
	}
	return os.Stdout
}

// Abs resolves path against Cwd, or the process's working directory when unset.
func (o Options) Abs(path string) (string, error) {
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	cwd := o.Cwd
	if cwd == "" {
		var err error
		if cwd, err = os.Getwd(); err != nil {
			return "", fmt.Errorf("duls: resolve the working directory: %w", err)
		}
	}
	return filepath.Join(cwd, path), nil
}

// ErrOut is the diagnostic stream: Stderr, or the process stderr when unset.
func (o Options) ErrOut() io.Writer {
	if o.Stderr != nil {
		return o.Stderr
	}
	return os.Stderr
}

func (o Options) styleOf() tui.Style {
	if o.Style != nil {
		return o.Style()
	}
	return tui.DepthOf(EnvLookup(o.Env))
}

// formOf chooses the answer's encoding. The flag wins over the environment, so
// a program that asked for the document always gets it (CLI.9).
func (o Options) formOf(w io.Writer, json bool) tui.Form {
	if json {
		return tui.Agent
	}
	if o.Form != nil {
		return o.Form(w)
	}
	return tui.DetectForm(w, EnvLookup(o.Env))
}

func (o Options) widthOf(w io.Writer) int {
	if o.Width != nil {
		return o.Width(w)
	}
	return tui.Width(w)
}

func (o Options) heightOf(w io.Writer) int {
	if o.Height != nil {
		return o.Height(w)
	}
	return tui.Height(w)
}

func (o Options) clock() func() time.Time {
	if o.Now != nil {
		return o.Now
	}
	return time.Now
}

// EnvLookup returns a getenv over env, the process environment as KEY=value
// pairs, with the last value winning.
func EnvLookup(env []string) func(string) string {
	values := environ(env)
	return func(name string) string { return values[name] }
}

// cacheDir is the record store's root: $XDG_CACHE_HOME/duls/v1, or
// $HOME/.cache/duls/v1 when XDG_CACHE_HOME is unset or relative, as the XDG
// base directory spec says, which ignores a relative value: it would name a
// directory of the scanned tree. It is empty, which means the store is off,
// only when neither gives a directory. The directory moves only at a release
// (architecture/cache.md).
func (o Options) cacheDir() string {
	lookup := EnvLookup(o.Env)
	base := lookup("XDG_CACHE_HOME")
	if !filepath.IsAbs(base) {
		home := lookup("HOME")
		if home == "" {
			return ""
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "duls", "v1")
}

func environ(env []string) map[string]string {
	values := make(map[string]string, len(env))
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 {
			values[kv[:i]] = kv[i+1:]
		}
	}
	return values
}
