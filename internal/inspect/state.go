package inspect

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

// state is the pass's folded facts. Only the orchestrator writes it, one whole
// batch or outcome per fold, so it is a correct partial view at every instant;
// a sink reads it through derive under the same lock (architecture/inspect.md).
type state struct {
	mu        sync.Mutex
	kinds     [Kinds]tally
	inspected int
	bytes     int64
	hashed    int
	modules   int
	// unreadable, ioErrors, vanished and skippedDirs are what the pass could
	// not read; unsized and ioUnsized count the regular files the listing
	// could not stat, and those of them an I/O error (EIO) hid.
	unreadable  int
	ioErrors    int
	vanished    int
	skippedDirs int
	unsized     int
	ioUnsized   int
	// notes are the markdown notes read whole and linked the notes another
	// note links to; unread counts the markdown files not read whole.
	notes  map[string]bool
	linked map[string]bool
	unread int
	// broken and tasks count per directory, "." for the root; packages holds
	// each directory with an inspected Go source file and whether it holds a
	// test file.
	broken   map[string]int64
	tasks    map[string]int64
	packages map[string]bool
	// sizes holds one listed file per inode of at least one byte until the
	// listing ends, and inodes the inodes it holds; unhashed counts the
	// colliding files the pass did not sum.
	sizes    map[int64][]job
	inodes   map[inode]bool
	unhashed int
	groups   map[digest][]member
	// files is every listed file, in listing order.
	files []File
}

type tally struct {
	files     int
	bytes     int64
	exts      map[string]int
	decoded   int
	min, max  Dimensions
	archives  int
	entries   int
	unpacked  int64
	wordFiles int
	words     int64
	notes     int
	links     int
	unchecked int
	goFiles   int
	paired    int
}

type inode struct {
	dev, ino uint64
}

type digest struct {
	size int64
	sum  [sha256.Size]byte
}

type member struct {
	rel  string
	kind Kind
}

func newState() *state {
	return &state{
		notes:    map[string]bool{},
		linked:   map[string]bool{},
		broken:   map[string]int64{},
		tasks:    map[string]int64{},
		packages: map[string]bool{},
		sizes:    map[int64][]job{},
		inodes:   map[inode]bool{},
		groups:   map[digest][]member{},
	}
}

// list folds one directory's listing: a skipped directory, the files it could
// not stat, and the sizes of its files, so the sizes that collide are known
// when the listing ends. A second link to an inode already held is the same
// file, never a copy (architecture/inspect.md).
func (s *state) list(b batch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b.skipped {
		s.skippedDirs++
	}
	s.unsized += b.unsized
	s.ioUnsized += b.ioErrors
	s.unread += b.markdown
	for _, j := range b.jobs {
		s.files = append(s.files, File{Rel: j.rel, Size: j.size, Mod: j.witness.Mod, Role: j.role, Source: j.source})
		if j.size == 0 {
			continue
		}
		if j.witness.Ino != 0 {
			key := inode{dev: j.witness.Dev, ino: j.witness.Ino}
			if s.inodes[key] {
				continue
			}
			s.inodes[key] = true
		}
		s.sizes[j.size] = append(s.sizes[j.size], j)
	}
}

// hashJobs returns one hash job per inode whose size another inode shares,
// largest size first, then by path. A size at or above large, when large is
// above zero, is not summed and counts as unhashed.
func (s *state) hashJobs(large int64) []job {
	s.mu.Lock()
	defer s.mu.Unlock()
	var sizes []int64
	for size, files := range s.sizes {
		if len(files) > 1 {
			sizes = append(sizes, size)
		}
	}
	slices.SortFunc(sizes, func(a, b int64) int { return cmp.Compare(b, a) })
	var jobs []job
	for _, size := range sizes {
		files := s.sizes[size]
		if large > 0 && size >= large {
			s.unhashed += len(files)
			continue
		}
		slices.SortFunc(files, func(a, b job) int { return strings.Compare(a.rel, b.rel) })
		for _, f := range files {
			f.op = opHash
			jobs = append(jobs, f)
		}
	}
	s.sizes, s.inodes = nil, nil
	return jobs
}

// fold applies one finished outcome whole.
func (s *state) fold(out outcome) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case out.status != done && out.op == opHash:
		s.unhashed++
	case out.status != done:
		switch out.status {
		case vanished:
			s.vanished++
		case ioFailed:
			s.ioErrors++
		default:
			s.unreadable++
		}
		if isMarkdown(out.name) {
			s.unread++
		}
	case out.op == opHash:
		s.hashed++
		key := digest{size: out.size, sum: out.sum}
		s.groups[key] = append(s.groups[key], member{rel: out.rel, kind: out.kind})
	default:
		s.inspect(out)
	}
}

func (s *state) inspect(out outcome) {
	t := &s.kinds[out.kind]
	t.files++
	t.bytes += out.size
	if t.exts == nil {
		t.exts = map[string]int{}
	}
	t.exts[role.Ext(out.name)]++
	s.inspected++
	s.bytes += out.size
	if out.decoded {
		t.decoded++
		if t.decoded == 1 || larger(t.min, out.pixels) {
			t.min = out.pixels
		}
		if t.decoded == 1 || larger(out.pixels, t.max) {
			t.max = out.pixels
		}
	}
	if out.zipped {
		t.archives++
		t.entries += out.entries
		t.unpacked = addCapped(t.unpacked, uint64(out.unpacked))
	}
	if out.name == "go.mod" {
		s.modules++
	}
	switch {
	case out.kind == Text && !out.read:
		if isMarkdown(out.name) {
			s.unread++
		}
	case out.kind == Text:
		t.wordFiles++
		t.words += out.prose.words
		if isMarkdown(out.name) {
			t.notes++
			t.links += out.prose.links
			t.unchecked += out.prose.unchecked
			s.notes[out.rel] = true
			for _, target := range out.prose.targets {
				s.linked[target] = true
			}
			add(s.broken, out.dir, int64(out.prose.broken))
			add(s.tasks, out.dir, int64(out.prose.tasks))
		}
	case out.kind == Code && role.Ext(out.name) == ".go" && out.role == role.Source:
		t.goFiles++
		if out.paired {
			t.paired++
		}
		s.packages[place(out.dir)] = out.tests
	}
}

// listed returns the listed files by path.
func (s *state) listed() []File {
	s.mu.Lock()
	defer s.mu.Unlock()
	files := slices.Clone(s.files)
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Rel, b.Rel) })
	return files
}

func (s *state) counters() (files, bytes, hashed int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(s.inspected), s.bytes, int64(s.hashed)
}

// live is the facts held right now, declared cut, for a sink.
func (s *state) live() Result {
	return s.result(scan.StopDeadline)
}

func (s *state) result(stopped scan.Stop) Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	return derive(s, stopped)
}

// derive is the one function from folded facts to a result: the cut pass, the
// finished pass and every live observation come from it. It reads s and never
// writes it, and it applies the bounds (architecture/inspect.md).
func derive(s *state, stopped scan.Stop) Result {
	whole := stopped == scan.StopNone && s.skippedDirs == 0 && s.unsized == 0 && s.ioUnsized == 0
	var unlinked map[string]int64
	if whole && s.unread == 0 {
		unlinked = map[string]int64{}
		for rel := range s.notes {
			if !entryNote(rel) && !s.linked[rel] {
				add(unlinked, path.Dir(rel), 1)
			}
		}
	}
	untested := map[string]int64{}
	for dir, tests := range s.packages {
		if !tests {
			add(untested, dir, 1)
		}
	}
	dup, tag, wasted := duplicates(s, whole)
	return Result{
		Kinds:       kinds(s, unlinked, untested),
		Duplicates:  dup,
		Notes:       notes(s, dup, tag, wasted, unlinked, untested),
		Inspected:   s.inspected,
		Bytes:       s.bytes,
		Unreadable:  s.unreadable + s.unsized,
		IOErrors:    s.ioErrors + s.ioUnsized,
		Vanished:    s.vanished,
		SkippedDirs: s.skippedDirs,
		Stopped:     stopped,
	}
}

func kinds(s *state, unlinked, untested map[string]int64) []KindFacts {
	out := []KindFacts{}
	for k := range Kinds {
		t := s.kinds[k]
		if t.files == 0 {
			continue
		}
		exts := ranked(t.exts)
		facts := KindFacts{Kind: Kind(k), Files: t.files, Bytes: t.bytes, ExtensionsMore: max(0, len(exts)-KindExtensions)}
		for _, ext := range exts[:min(len(exts), KindExtensions)] {
			facts.Extensions = append(facts.Extensions, Extension{Ext: ext, Files: t.exts[ext]})
		}
		switch Kind(k) {
		case Image:
			facts.Pixels = &Pixels{Decoded: t.decoded, Min: t.min, Max: t.max}
		case Archive:
			facts.Zip = &Zip{Archives: t.archives, Entries: t.entries, Unpacked: t.unpacked}
		case Text:
			facts.Words = &Words{Files: t.wordFiles, Words: t.words}
			if t.notes > 0 {
				facts.Markdown = &Markdown{
					Files: t.notes, Links: t.links, Unchecked: t.unchecked,
					Broken: int(total(s.broken)), Tasks: int(total(s.tasks)), Unlinked: -1,
				}
				if unlinked != nil {
					facts.Markdown.Unlinked = int(total(unlinked))
				}
			}
		case Code:
			if t.goFiles > 0 || s.modules > 0 {
				facts.Go = &Go{
					Modules: s.modules, Packages: len(s.packages), Untested: int(total(untested)),
					Files: t.goFiles, Paired: t.paired,
				}
			}
		}
		out = append(out, facts)
	}
	slices.SortStableFunc(out, func(a, b KindFacts) int {
		if a.Bytes != b.Bytes {
			return cmp.Compare(b.Bytes, a.Bytes)
		}
		return cmp.Compare(b.Files, a.Files)
	})
	return out
}

// duplicates groups the summed inodes by size and sum and keeps the groups that
// waste the most. It also returns the kind tag of the copies, their one kind or
// All, and the bytes the copies waste in every directory, uncapped. Exact needs
// a whole pass and every colliding inode summed.
func duplicates(s *state, whole bool) (Duplicates, Kind, map[string]int64) {
	dup := Duplicates{Exact: whole && s.unhashed == 0, Unhashed: s.unhashed, Groups: []Group{}, Where: []Place{}}
	where := map[string]*Place{}
	wasted := map[string]int64{}
	tag, tagged := Other, false
	var groups []Group
	for key, members := range s.groups {
		if len(members) < 2 {
			continue
		}
		paths := make([]string, 0, len(members))
		for _, m := range members {
			paths = append(paths, m.rel)
			switch {
			case !tagged:
				tag, tagged = m.kind, true
			case tag != m.kind:
				tag = All
			}
		}
		slices.Sort(paths)
		groups = append(groups, Group{Size: key.size, Sum: hex.EncodeToString(key.sum[:]), Paths: paths})
		for _, copied := range paths[1:] {
			dir := path.Dir(copied)
			if where[dir] == nil {
				where[dir] = &Place{Path: dir}
			}
			where[dir].Files++
			where[dir].Bytes += key.size
			wasted[dir] += key.size
			dup.Files++
			dup.Bytes += key.size
		}
	}
	slices.SortFunc(groups, func(a, b Group) int {
		wa, wb := a.Size*int64(len(a.Paths)-1), b.Size*int64(len(b.Paths)-1)
		if wa != wb {
			return cmp.Compare(wb, wa)
		}
		if a.Size != b.Size {
			return cmp.Compare(b.Size, a.Size)
		}
		return strings.Compare(a.Paths[0], b.Paths[0])
	})
	dup.GroupsMore = max(0, len(groups)-DuplicateGroups)
	for _, g := range groups[:min(len(groups), DuplicateGroups)] {
		g.More = max(0, len(g.Paths)-GroupPaths)
		g.Paths = g.Paths[:min(len(g.Paths), GroupPaths)]
		dup.Groups = append(dup.Groups, g)
	}
	places := make([]Place, 0, len(where))
	for _, dir := range slices.Sorted(maps.Keys(where)) {
		places = append(places, *where[dir])
	}
	slices.SortStableFunc(places, func(a, b Place) int {
		if a.Bytes != b.Bytes {
			return cmp.Compare(b.Bytes, a.Bytes)
		}
		return cmp.Compare(b.Files, a.Files)
	})
	dup.WhereMore = max(0, len(places)-DuplicatePlaces)
	dup.Where = append(dup.Where, places[:min(len(places), DuplicatePlaces)]...)
	return dup, tag, wasted
}

// notes builds the findings: byte notes first by bytes, then count notes by
// count, ties by what they state. Each lists its largest locations.
func notes(s *state, dup Duplicates, tag Kind, wasted, unlinked, untested map[string]int64) []Note {
	out := []Note{}
	if dup.Bytes > 0 {
		out = append(out, note(tag, dup.Bytes, UnitBytes, duplicatedIn(dup.Files), wasted))
	}
	for _, n := range []struct {
		kind Kind
		unit Unit
		what string
		at   map[string]int64
	}{
		{Text, UnitLinks, "broken links", s.broken},
		{Text, UnitTasks, "open tasks", s.tasks},
		{Text, UnitNotes, "notes with no inbound link", unlinked},
		{Code, UnitPackages, "Go packages without a test", untested},
	} {
		if quantity := total(n.at); quantity > 0 {
			out = append(out, note(n.kind, quantity, n.unit, n.what, n.at))
		}
	}
	slices.SortFunc(out, func(a, b Note) int {
		if (a.Unit == UnitBytes) != (b.Unit == UnitBytes) {
			if a.Unit == UnitBytes {
				return -1
			}
			return 1
		}
		if a.Quantity != b.Quantity {
			return cmp.Compare(b.Quantity, a.Quantity)
		}
		return strings.Compare(a.What, b.What)
	})
	return out
}

// note is one finding with its largest locations and how many more there are.
func note(kind Kind, quantity int64, unit Unit, what string, at map[string]int64) Note {
	dirs := ranked(at)
	n := Note{Kind: kind, Quantity: quantity, Unit: unit, What: what, More: max(0, len(dirs)-NoteLocations)}
	for _, dir := range dirs[:min(len(dirs), NoteLocations)] {
		n.Where = append(n.Where, Location{Path: dir, Count: at[dir]})
	}
	return n
}

// duplicatedIn states the copies a duplicates note counts.
func duplicatedIn(files int) string {
	if files == 1 {
		return "duplicated in 1 file"
	}
	return fmt.Sprintf("duplicated in %d files", files)
}

// ranked returns a map's keys by count, largest first, ties by key.
func ranked[N int | int64](at map[string]N) []string {
	keys := slices.Collect(maps.Keys(at))
	slices.SortFunc(keys, func(a, b string) int {
		if at[a] != at[b] {
			return cmp.Compare(at[b], at[a])
		}
		return strings.Compare(a, b)
	})
	return keys
}

func total(at map[string]int64) int64 {
	var sum int64
	for _, count := range at {
		sum += count
	}
	return sum
}

// add counts n in a directory, "." for the root; a zero adds no location.
func add(at map[string]int64, dir string, n int64) {
	if n <= 0 {
		return
	}
	at[place(dir)] += n
}

// place names a directory below the root, "." for the root itself.
func place(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

// larger orders dimensions by pixel count, then width, then height, so the
// smallest and largest image are the same at any fold order.
func larger(a, b Dimensions) bool {
	pa, pb := int64(a.Width)*int64(a.Height), int64(b.Width)*int64(b.Height)
	if pa != pb {
		return pa > pb
	}
	if a.Width != b.Width {
		return a.Width > b.Width
	}
	return a.Height > b.Height
}
