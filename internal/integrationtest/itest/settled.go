package itest

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// settle is the store's settle window, 2 s, and a margin: a fact whose
// witness is younger is never stored (architecture/cache.md).
const settle = 2100 * time.Millisecond

// pollEvery is the longest Main sleeps at once while it waits out the settle
// window.
const pollEvery = 100 * time.Millisecond

// Tree is a fixture Main writes before any scenario runs, so every file of it
// is settled once the scenarios start: its name, and its files by slash path
// with their content. A scenario only reads a tree, with its own store; one
// that writes into its tree marks it Written, and then the tree is that
// scenario's alone: Main writes one copy per run of the scenarios
// (-test.count), and each Settled call takes the next.
type Tree struct {
	Name    string
	Files   map[string]string
	Written bool
}

type settledTree struct {
	mu      sync.Mutex
	roots   []string
	next    int
	written bool
}

// settledTrees holds the trees Main wrote, by name, and treesWritten when it
// had written them; Main sets both before any scenario runs.
var (
	settledTrees map[string]*settledTree
	treesWritten time.Time
)

// Settled returns the root of the tree Main wrote under name, once every file
// of it is older than the settle window, so the store keeps its facts. It
// waits out what is left of the window, at most pollEvery at a time.
func Settled(t *testing.T, name string) string {
	t.Helper()
	waitSettled(treesWritten)
	tree := settledTrees[name]
	if tree == nil {
		t.Fatalf("itest: Main wrote no tree %q", name)
	}
	tree.mu.Lock()
	defer tree.mu.Unlock()
	if !tree.written {
		return tree.roots[0]
	}
	if tree.next >= len(tree.roots) {
		t.Fatalf("itest: tree %q has no unused copy: Main wrote %d, one per run", name, len(tree.roots))
	}
	root := tree.roots[tree.next]
	tree.next++
	return root
}

// runs is how many times the scenarios run, -test.count.
func runs() int {
	if f := flag.Lookup("test.count"); f != nil {
		if n, err := strconv.Atoi(f.Value.String()); err == nil && n > 0 {
			return n
		}
	}
	return 1
}

// writeTrees writes each tree under dir: one copy, or runs copies of a
// written one.
func writeTrees(dir string, trees []Tree, runs int) (map[string]*settledTree, error) {
	out := make(map[string]*settledTree, len(trees))
	for _, tree := range trees {
		if out[tree.Name] != nil {
			return nil, fmt.Errorf("two trees are named %q", tree.Name)
		}
		copies := 1
		if tree.Written {
			copies = runs
		}
		st := &settledTree{written: tree.Written}
		for i := range copies {
			root := filepath.Join(dir, tree.Name, strconv.Itoa(i))
			for name, body := range tree.Files {
				path := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					return nil, err
				}
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					return nil, err
				}
			}
			st.roots = append(st.roots, root)
		}
		out[tree.Name] = st
	}
	return out, nil
}

// waitSettled sleeps, at most pollEvery at a time, until the settle window
// has passed since writtenAt, which no written file's mtime or ctime is later
// than.
func waitSettled(writtenAt time.Time) {
	for wait := time.Until(writtenAt.Add(settle)); wait > 0; wait = time.Until(writtenAt.Add(settle)) {
		time.Sleep(min(wait, pollEvery))
	}
}
