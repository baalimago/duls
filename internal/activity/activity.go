// Package activity ranks what is hot in a tree: the files recent commits
// changed most, from a read-only `git log`, or the newest files by mtime, or
// the largest, when git cannot say. It runs beside phase 3's content pass and
// ranks at the join (architecture/activity.md).
package activity

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

// Status is what became of git: why the ranking used it or not.
type Status uint8

const (
	// GitAbsent: no git binary on PATH.
	GitAbsent Status = iota
	// GitNotRepo: the root is not in a git work tree.
	GitNotRepo
	// GitShallow: the clone is shallow, so its history is not the tree's.
	GitShallow
	// GitFailed: git refused the repository, exited non-zero, or wrote what
	// the parser does not read.
	GitFailed
	// GitCut: the run's context ended while git ran; its output is dropped.
	GitCut
	// GitOK: the log was read whole.
	GitOK
)

var statusNames = [...]string{"absent", "not-a-repo", "shallow", "failed", "cut", "ok"}

func (s Status) String() string {
	if int(s) >= len(statusNames) {
		return "status(" + strconv.Itoa(int(s)) + ")"
	}
	return statusNames[s]
}

// Source is what ranked the files.
type Source uint8

const (
	// SourceGit ranks by lines changed in the kept commits.
	SourceGit Source = iota
	// SourceMtime ranks the newest files first.
	SourceMtime
	// SourceSize ranks the largest files first.
	SourceSize
)

var sourceNames = [...]string{"git", "mtime", "size"}

func (s Source) String() string {
	if int(s) >= len(sourceNames) {
		return "source(" + strconv.Itoa(int(s)) + ")"
	}
	return sourceNames[s]
}

// The ranking's bounds (architecture/activity.md).
const (
	// TopFiles is the most ranked files a result lists.
	TopFiles = 8
	// TopAnchors is the most anchors a result lists.
	TopAnchors = 8
	// PoolFiles is the most ranked files the pool holds.
	PoolFiles = 200
	// SharedMtime is the share of files, in percent, above which one mtime
	// second means the mtimes do not spread: a fresh clone, copy or unzip.
	SharedMtime = 50
)

// Ranked is one file of the ranking with the test files that travel with it.
// Churn and Commits cover the file and its tests, and are -1 when git did not
// rank; Churn alone is -1 when a binary change left the lines unproven.
// Tests counts the test files of a Go source file, and is -1 for any other
// file, where pairing does not apply.
type Ranked struct {
	Path    string
	Bytes   int64
	Churn   int64
	Commits int
	Tests   int
}

// Result is the ranking: its source, what became of git, the commits git kept
// and skipped, the top files and anchors with how many more, and the pool, the
// first PoolFiles ranked files and every anchor, which the document leaves out.
type Result struct {
	Source      Source
	Git         Status
	Stopped     scan.Stop
	Commits     int
	SkippedBots int
	SkippedMass int
	Top         []Ranked
	TopMore     int
	Anchors     []string
	AnchorsMore int
	Pool        []string
}

// Rank ranks the files phase 3 listed by what log proved, or by mtime or size
// when it proved nothing. Generated and vendored files are never ranked, and a
// Go test file that names a source travels with it. It is a pure function of
// its inputs.
func Rank(log Log, files []inspect.File) Result {
	r := Result{Git: log.Status, Stopped: log.Stopped}
	if log.Status == GitOK {
		r.Commits, r.SkippedBots, r.SkippedMass = log.history.commits, log.history.bots, log.history.mass
	}
	byRel := map[string]inspect.File{}
	for _, f := range files {
		if f.Role != role.Generated && f.Role != role.Vendored {
			byRel[f.Rel] = f
		}
	}
	entries := map[string]*entry{}
	for _, f := range byRel {
		owner := f.Rel
		if _, ok := byRel[f.Source]; f.Source != "" && ok {
			owner = f.Source
		}
		e := entries[owner]
		if e == nil {
			e = &entry{file: byRel[owner]}
			entries[owner] = e
		}
		if owner != f.Rel {
			e.tests = append(e.tests, f.Rel)
		}
	}
	ranked := gitRanked(log, entries)
	r.Source = SourceGit
	if len(ranked) == 0 {
		r.Source = fallback(byRel)
		ranked = ordered(entries, r.Source)
	}
	r.TopMore = max(0, len(ranked)-TopFiles)
	r.Top = ranked[:min(len(ranked), TopFiles)]
	anchors := anchorsOf(byRel)
	r.AnchorsMore = max(0, len(anchors)-TopAnchors)
	r.Anchors = anchors[:min(len(anchors), TopAnchors)]
	for _, e := range ranked[:min(len(ranked), PoolFiles)] {
		r.Pool = append(r.Pool, e.Path)
	}
	for _, a := range anchors {
		if !slices.Contains(r.Pool, a) {
			r.Pool = append(r.Pool, a)
		}
	}
	return r
}

// entry is one ranked file with the test files that travel with it.
type entry struct {
	file  inspect.File
	tests []string
}

// paired is the count of test files a Go source file pairs with, and -1 for
// any other file: pairing applies to Go source alone.
func (e *entry) paired() int {
	if e.file.Role != role.Source || role.Ext(e.file.Rel) != ".go" {
		return -1
	}
	return len(e.tests)
}

// gitRanked ranks the entries git saw change: those with proven churn first,
// by churn, then commits; then those a binary change left unproven, by
// commits; the path breaks a tie. An entry git never saw is not hot and is
// left out.
func gitRanked(log Log, entries map[string]*entry) []Ranked {
	if log.Status != GitOK {
		return nil
	}
	var out []Ranked
	for rel, e := range entries {
		var churn int64
		var commits [][]int
		binary := false
		for _, p := range append([]string{rel}, e.tests...) {
			if t := log.history.files[p]; t != nil {
				churn += t.churn
				binary = binary || t.binary
				commits = append(commits, t.commits)
			}
		}
		if len(commits) == 0 {
			continue
		}
		if binary {
			churn = -1
		}
		out = append(out, Ranked{Path: rel, Bytes: e.file.Size, Churn: churn, Commits: distinct(commits), Tests: e.paired()})
	}
	slices.SortFunc(out, func(a, b Ranked) int {
		if (a.Churn < 0) != (b.Churn < 0) {
			return cmp.Compare(min(b.Churn, 0), min(a.Churn, 0))
		}
		if a.Churn != b.Churn {
			return cmp.Compare(b.Churn, a.Churn)
		}
		if a.Commits != b.Commits {
			return cmp.Compare(b.Commits, a.Commits)
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out
}

// fallback is mtime when the files' mtimes spread, and size when more than
// SharedMtime percent of them share one mtime second.
func fallback(files map[string]inspect.File) Source {
	seconds := map[int64]int{}
	most := 0
	for _, f := range files {
		s := f.Mod.Unix()
		seconds[s]++
		most = max(most, seconds[s])
	}
	if len(files) == 0 || most*100 > SharedMtime*len(files) {
		return SourceSize
	}
	return SourceMtime
}

// ordered ranks every entry by its own mtime, newest first, or by its size,
// largest first, ties by path.
func ordered(entries map[string]*entry, by Source) []Ranked {
	files := make([]*entry, 0, len(entries))
	for _, e := range entries {
		files = append(files, e)
	}
	slices.SortFunc(files, func(a, b *entry) int {
		if by == SourceMtime && !a.file.Mod.Equal(b.file.Mod) {
			return b.file.Mod.Compare(a.file.Mod)
		}
		if by == SourceSize && a.file.Size != b.file.Size {
			return cmp.Compare(b.file.Size, a.file.Size)
		}
		return strings.Compare(a.file.Rel, b.file.Rel)
	})
	out := make([]Ranked, 0, len(files))
	for _, e := range files {
		out = append(out, Ranked{Path: e.file.Rel, Bytes: e.file.Size, Churn: -1, Commits: -1, Tests: e.paired()})
	}
	return out
}

// distinct counts the commits in sorted lists of commit indexes.
func distinct(lists [][]int) int {
	seen := map[int]bool{}
	for _, list := range lists {
		for _, c := range list {
			seen[c] = true
		}
	}
	return len(seen)
}

// rootAnchors are the root's own files a newcomer opens first, in rank order
// after a README: the agent and model guides, the manifests, and the Go entry
// point.
var rootAnchors = []string{
	"AGENTS.md", "CLAUDE.md", "go.mod", "package.json", "Cargo.toml", "pyproject.toml", "main.go",
}

// docsDirs are the top-level directories whose README or index is an anchor.
var docsDirs = []string{"architecture", "docs", "doc"}

// anchor ranks a path that is project-level context: a README of the root,
// one of rootAnchors, the README or index of a top-level docs directory, or a
// cmd/<name>/main.go entry point. Nothing deeper is an anchor
// (architecture/activity.md).
func anchor(rel string) (int, bool) {
	parts := strings.Split(rel, "/")
	name := parts[len(parts)-1]
	upper := strings.ToUpper(name)
	switch {
	case len(parts) == 1 && strings.HasPrefix(upper, "README"):
		return 0, true
	case len(parts) == 1 && slices.Contains(rootAnchors, name):
		return 1 + slices.Index(rootAnchors, name), true
	case len(parts) == 2 && slices.Contains(docsDirs, parts[0]) && (upper == "README.MD" || upper == "README" || upper == "INDEX.MD"):
		return 1 + len(rootAnchors), true
	case len(parts) == 3 && parts[0] == "cmd" && name == "main.go":
		return 2 + len(rootAnchors), true
	}
	return 0, false
}

// anchorsOf lists the anchors that exist by rank, then path.
func anchorsOf(files map[string]inspect.File) []string {
	rank := map[string]int{}
	for rel := range files {
		if r, ok := anchor(rel); ok {
			rank[rel] = r
		}
	}
	out := slices.Collect(maps.Keys(rank))
	slices.SortFunc(out, func(a, b string) int {
		if rank[a] != rank[b] {
			return cmp.Compare(rank[a], rank[b])
		}
		return strings.Compare(a, b)
	})
	return out
}
