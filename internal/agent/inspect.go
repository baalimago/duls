package agent

import (
	"github.com/baalimago/duls/internal/activity"
	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/plan"
)

// Inspect is phase 3's facts within the bounds of inspect.Result: what the
// pass could not read, every kind, the duplicates, the notes, and what is hot
// (architecture/agent.md).
type Inspect struct {
	Unreadable  int         `json:"unreadable"`
	Vanished    int         `json:"vanished"`
	SkippedDirs int         `json:"skippedDirs"`
	Kinds       []KindShare `json:"kinds"`
	Duplicates  Duplicates  `json:"duplicates"`
	Notes       []Note      `json:"notes"`
	Activity    *Activity   `json:"activity,omitempty"`
}

// KindShare is one kind's inspected files, their bytes, their share of the
// view's bytes, its largest extensions and how many more, and the facts the
// kind reads.
type KindShare struct {
	Kind           string      `json:"kind"`
	Files          int         `json:"files"`
	Bytes          int64       `json:"bytes"`
	Share          int         `json:"share"`
	Extensions     []Extension `json:"extensions"`
	ExtensionsMore int         `json:"extensionsMore"`
	Facts          *KindFacts  `json:"facts,omitempty"`
}

// Extension is one final extension of a kind and its file count.
type Extension struct {
	Ext   string `json:"ext"`
	Files int    `json:"files"`
}

// KindFacts holds the one section a kind reads.
type KindFacts struct {
	Pixels   *Pixels   `json:"pixels,omitempty"`
	Zip      *Zip      `json:"zip,omitempty"`
	Words    *Words    `json:"words,omitempty"`
	Markdown *Markdown `json:"markdown,omitempty"`
	Go       *Go       `json:"go,omitempty"`
}

// Pixels states the images decoded and the smallest and largest by pixel
// count, null while none was decoded.
type Pixels struct {
	Decoded int         `json:"decoded"`
	Min     *Dimensions `json:"min"`
	Max     *Dimensions `json:"max"`
}

// Dimensions are an image's width and height in pixels.
type Dimensions struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Zip states the zip archives decoded and what their central directories
// declare, null while none was decoded.
type Zip struct {
	Archives      int    `json:"archives"`
	Entries       *int   `json:"entries"`
	UnpackedBytes *int64 `json:"unpackedBytes"`
}

// Words states the text files read whole and their words, null while none
// was read.
type Words struct {
	Files int    `json:"files"`
	Words *int64 `json:"words"`
}

// Markdown states the notes read whole and what they hold. Unlinked is null
// unless the pass read every note.
type Markdown struct {
	Files          int  `json:"files"`
	Links          int  `json:"links"`
	BrokenLinks    int  `json:"brokenLinks"`
	UncheckedLinks int  `json:"uncheckedLinks"`
	OpenTasks      int  `json:"openTasks"`
	Unlinked       *int `json:"unlinked"`
}

// Go states the go.mod files, the packages, those without a test, the Go
// source files, and those a test file names.
type Go struct {
	Modules  int `json:"modules"`
	Packages int `json:"packages"`
	Untested int `json:"untested"`
	Files    int `json:"files"`
	Paired   int `json:"paired"`
}

// Duplicates states the copies beyond the first of each group of equal files,
// the bytes they waste, the colliding files left unsummed, the groups that
// waste the most, and the directories holding the most.
type Duplicates struct {
	Files      int     `json:"files"`
	Bytes      int64   `json:"bytes"`
	Exact      bool    `json:"exact"`
	Unhashed   int     `json:"unhashed"`
	Groups     []Group `json:"groups"`
	GroupsMore int     `json:"groupsMore"`
	Where      []Place `json:"where"`
	WhereMore  int     `json:"whereMore"`
}

// Group is one set of equal files: one file's bytes, the sha256, the first
// paths, and how many more.
type Group struct {
	Bytes  int64    `json:"bytes"`
	SHA256 string   `json:"sha256"`
	Paths  []string `json:"paths"`
	More   int      `json:"more"`
}

// Place is one directory's copies and the bytes they waste.
type Place struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

// Note is one finding with its largest locations and how many more.
type Note struct {
	Kind     string     `json:"kind"`
	Quantity int64      `json:"quantity"`
	Unit     string     `json:"unit"`
	What     string     `json:"what"`
	Where    []Location `json:"where"`
	More     int        `json:"more"`
}

// Location is one directory's part of a note, "." for the root.
type Location struct {
	Path  string `json:"path"`
	Count int64  `json:"count"`
}

// inspected states phase 3's facts, or nothing when the pass never started.
func inspected(r *inspect.Result, hot *activity.Result, totalBytes int64) *Inspect {
	if r == nil {
		return nil
	}
	out := &Inspect{
		Activity:    active(hot),
		Unreadable:  r.Unreadable,
		Vanished:    r.Vanished,
		SkippedDirs: r.SkippedDirs,
		Kinds:       make([]KindShare, 0, len(r.Kinds)),
		Duplicates:  duplicates(r.Duplicates),
		Notes:       make([]Note, 0, len(r.Notes)),
	}
	for _, k := range r.Kinds {
		exts := make([]Extension, 0, len(k.Extensions))
		for _, e := range k.Extensions {
			exts = append(exts, Extension{Ext: e.Ext, Files: e.Files})
		}
		out.Kinds = append(out.Kinds, KindShare{
			Kind: k.Kind.String(), Files: k.Files, Bytes: k.Bytes, Share: plan.Share(k.Bytes, totalBytes),
			Extensions: exts, ExtensionsMore: k.ExtensionsMore, Facts: kindFacts(k),
		})
	}
	for _, n := range r.Notes {
		where := make([]Location, 0, len(n.Where))
		for _, l := range n.Where {
			where = append(where, Location(l))
		}
		out.Notes = append(out.Notes, Note{
			Kind: n.Kind.String(), Quantity: n.Quantity, Unit: n.Unit.String(), What: n.What, Where: where, More: n.More,
		})
	}
	return out
}

func kindFacts(k inspect.KindFacts) *KindFacts {
	facts := KindFacts{}
	if p := k.Pixels; p != nil {
		facts.Pixels = &Pixels{Decoded: p.Decoded}
		if p.Decoded > 0 {
			small, large := Dimensions(p.Min), Dimensions(p.Max)
			facts.Pixels.Min, facts.Pixels.Max = &small, &large
		}
	}
	if z := k.Zip; z != nil {
		facts.Zip = &Zip{Archives: z.Archives}
		if z.Archives > 0 {
			entries, unpacked := z.Entries, z.Unpacked
			facts.Zip.Entries, facts.Zip.UnpackedBytes = &entries, &unpacked
		}
	}
	if w := k.Words; w != nil {
		facts.Words = &Words{Files: w.Files}
		if w.Files > 0 {
			words := w.Words
			facts.Words.Words = &words
		}
	}
	if m := k.Markdown; m != nil {
		facts.Markdown = &Markdown{
			Files: m.Files, Links: m.Links, BrokenLinks: m.Broken, UncheckedLinks: m.Unchecked, OpenTasks: m.Tasks,
		}
		if m.Unlinked >= 0 {
			unlinked := m.Unlinked
			facts.Markdown.Unlinked = &unlinked
		}
	}
	if g := k.Go; g != nil {
		goFacts := Go(*g)
		facts.Go = &goFacts
	}
	if facts == (KindFacts{}) {
		return nil
	}
	return &facts
}

func duplicates(d inspect.Duplicates) Duplicates {
	out := Duplicates{
		Files: d.Files, Bytes: d.Bytes, Exact: d.Exact, Unhashed: d.Unhashed,
		Groups: make([]Group, 0, len(d.Groups)), GroupsMore: d.GroupsMore,
		Where: make([]Place, 0, len(d.Where)), WhereMore: d.WhereMore,
	}
	for _, g := range d.Groups {
		out.Groups = append(out.Groups, Group{Bytes: g.Size, SHA256: g.Sum, Paths: g.Paths, More: g.More})
	}
	for _, p := range d.Where {
		out.Where = append(out.Where, Place(p))
	}
	return out
}
