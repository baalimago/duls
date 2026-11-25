package inspect

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

// batch is what the listing proved about one directory: its file jobs in
// dispatch order, or that it was skipped, and the regular files it could not
// stat: unsized, and ioErrors for those an I/O error (EIO) hid.
type batch struct {
	jobs     []job
	skipped  bool
	unsized  int
	ioErrors int
	markdown int
}

// lister lists the walk's directories again with the walk's filters, through
// the root so no path leaves it, and only while each directory is still the
// one the walk listed (architecture/inspect.md).
type lister struct {
	root *os.Root
	path string
	opts Options
}

// run sends one batch per directory in DirSeq order and closes out when every
// directory is listed or the pass ends.
func (l lister) run(ctx context.Context, dirs []scan.Dir, out chan<- batch) {
	defer close(out)
	for _, dir := range dirs {
		if ctx.Err() != nil {
			return
		}
		b := l.list(dir)
		if len(b.jobs) == 0 && !b.skipped && b.unsized == 0 && b.ioErrors == 0 {
			continue
		}
		select {
		case out <- b:
		case <-ctx.Done():
			return
		}
	}
}

// list returns a directory's regular files, largest first, ties by path. A
// hidden entry without All, a directory, a symlink and an entry an exclude
// pattern matches are left out, as the walk left them out. A directory that is
// no longer the one the walk listed (gone, refused, swapped for a symlink or a
// file, or changed since, by its witness) is skipped whole, so the pass never
// reads a file the walk did not count.
func (l lister) list(dir scan.Dir) batch {
	if l.root == nil {
		return batch{skipped: true}
	}
	entries, err := scan.Relist(l.path, dir)
	if err != nil {
		return batch{skipped: true}
	}
	path := filepath.Join(l.path, filepath.FromSlash(dir.Path))
	var b batch
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !l.opts.All && strings.HasPrefix(name, ".") {
			continue
		}
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		abs := filepath.Join(path, name)
		if l.opts.Exclude.Match(filepath.ToSlash(abs)) == scan.Excluded {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if entry.Type().IsRegular() {
				if errors.Is(err, syscall.EIO) {
					b.ioErrors++
				} else {
					b.unsized++
				}
				if isMarkdown(name) {
					b.markdown++
				}
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		rel := join(dir.Path, name)
		names = append(names, name)
		b.jobs = append(b.jobs, job{
			op: opRead, path: abs, rel: rel, dir: dir.Path, name: name,
			size: info.Size(), witness: scan.WitnessOf(info), role: role.Of(rel),
		})
	}
	l.remembered(path, b.jobs)
	pairs, tests := paired(names)
	sources := map[string]bool{}
	for _, source := range pairs {
		sources[source] = true
	}
	for i := range b.jobs {
		j := &b.jobs[i]
		j.paired, j.tests = sources[j.name], tests
		if source, ok := pairs[j.name]; ok {
			j.source = join(dir.Path, source)
		}
	}
	slices.SortFunc(b.jobs, func(a, b job) int {
		if a.size != b.size {
			return cmp.Compare(b.size, a.size)
		}
		return strings.Compare(a.rel, b.rel)
	})
	return b
}

// paired returns, for each Go test file of one directory that names a source
// file, the name of that source, and whether the directory holds a test file
// at all. x_test.go, x_internal_test.go and every x_*_test.go name x.go; a test
// file names the source with the longest stem it starts with.
func paired(names []string) (map[string]string, bool) {
	var stems, tests []string
	for _, name := range names {
		switch {
		case strings.HasSuffix(name, "_test.go"):
			tests = append(tests, name)
		case strings.HasSuffix(name, ".go"):
			stems = append(stems, strings.TrimSuffix(name, ".go"))
		}
	}
	pairs := map[string]string{}
	for _, test := range tests {
		best := ""
		for _, stem := range stems {
			if len(stem) > len(best) && strings.HasPrefix(test, stem+"_") {
				best = stem
			}
		}
		if best != "" {
			pairs[test] = best + ".go"
		}
	}
	return pairs, len(tests) > 0
}

// remembered attaches to each job what the store holds for its file, asking
// once for the directory.
func (l lister) remembered(dir string, jobs []job) {
	if l.opts.Store == nil || len(jobs) == 0 {
		return
	}
	held := l.opts.Store.FactsIn(dir)
	for i := range jobs {
		if facts, ok := held.File(jobs[i].name, jobs[i].witness); ok {
			jobs[i].cached = &facts
		}
	}
}

func join(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}
