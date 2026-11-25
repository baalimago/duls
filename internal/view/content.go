package view

import (
	"fmt"
	"strings"

	"github.com/baalimago/duls/internal/activity"
	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/plan"
	"github.com/baalimago/duls/internal/tui"
)

// Content is phase 3 as the visual form draws it: the content pass's facts,
// the ranking when it is known, and the walk's files and bytes, which are the
// whole every bar and share is a part of.
type Content struct {
	Inspect  *inspect.Result
	Activity *activity.Result
	Files    int
	Bytes    int64
}

const (
	// kindCol is the width of a kind's or a note's tag.
	kindCol = 9
	// noteQuantityCol is the narrowest a note's quantity column is.
	noteQuantityCol = 8
	// noteWhatCap bounds a note's what column.
	noteWhatCap = 34
	// detailWidth is the width below which the extensions and the where
	// columns are dropped before anything is cut.
	detailWidth = 80
	// tagWidth is the width below which a note drops its kind tag and its
	// quantity column narrows to the widest quantity, so what it is survives.
	tagWidth = 60
	// shownExtensions is the most extensions a bar names.
	shownExtensions = 3
	// shownLocations is the most locations a note names.
	shownLocations = 2
	// shownNotes is the most notes the visual form lists.
	shownNotes = 8
	// eighths are the partial blocks a bar ends in.
	eighths = " ▏▎▍▌▋▊▉"
)

func (renderer) Sections(c Content, opts Options) []string {
	if c.Inspect == nil {
		return nil
	}
	width := clampWidth(opts.Width)
	r := c.Inspect
	lines := []string{"", "  " + opts.Style.Dim(cut(accountingLine(c), width-2))}
	barWidth := min(max(width/6, 8), 24)
	for _, k := range r.Kinds {
		lines = append(lines, kindLine(k, c.Bytes, barWidth, width, opts))
	}
	if hot := hotLine(c.Activity, width-2, opts.Bytes); hot != "" {
		lines = append(lines, "  "+hot)
	}
	notes := r.Notes[:min(len(r.Notes), shownNotes)]
	if len(notes) == 0 {
		return lines
	}
	cols := noteColumns{tag: kindCol + 1, quantity: noteQuantityCol}
	if width < tagWidth {
		cols = noteColumns{}
	}
	for _, n := range notes {
		cols.what = max(cols.what, tui.Cells(n.What))
		cols.quantity = max(cols.quantity, tui.Cells(noteCount(n, n.Quantity, opts.Bytes)))
	}
	cols.what = min(cols.what, noteWhatCap, max(1, width-2-cols.tag-cols.quantity-2))
	lines = append(lines, "")
	for _, n := range notes {
		lines = append(lines, noteLine(n, cols, width, opts))
	}
	return lines
}

// noteColumns are the widths of a note's tag (0 when it is dropped), quantity
// and what columns.
type noteColumns struct {
	tag, quantity, what int
}

// accountingLine states what the pass read of the walk's files, and what it
// could not.
func accountingLine(c Content) string {
	r := c.Inspect
	parts := []string{"inspected " + siCount(int64(r.Inspected)) + " of " + siCount(int64(c.Files))}
	for _, part := range []struct {
		name string
		n    int
	}{{"unreadable", r.Unreadable}, {"vanished", r.Vanished}, {"skipped dirs", r.SkippedDirs}} {
		if part.n > 0 {
			parts = append(parts, part.name+" "+siCount(int64(part.n)))
		}
	}
	return strings.Join(parts, " · ")
}

// kindLine is one kind's bar: its length is the kind's inspected bytes over
// the walk's bytes, so it only grows while the pass runs.
func kindLine(k inspect.KindFacts, whole int64, barWidth, width int, opts Options) string {
	head := pad(k.Kind.String(), kindCol) + " "
	tail := " " + right(percent(plan.Share(k.Bytes, whole), k.Bytes), 4) + " " + right(siCount(int64(k.Files)), 6)
	var details []string
	if width >= detailWidth {
		if exts := extensionsOf(k); exts != "" {
			details = append(details, exts)
		}
	}
	if facts := factsOf(k, opts.Bytes); facts != "" {
		details = append(details, facts)
	}
	line := "  " + head + opts.Style.Accent(bar(k.Bytes, whole, barWidth)) + tail
	room := width - 2 - tui.Cells(head) - barWidth - tui.Cells(tail) - 2
	if len(details) > 0 && room > 1 {
		line += "  " + opts.Style.Dim(cut(strings.Join(details, " · "), room))
	}
	return line
}

// bar draws part of whole in width cells of eighths, padded to width.
func bar(part, whole int64, width int) string {
	if whole <= 0 || part <= 0 {
		return strings.Repeat(" ", width)
	}
	cells := min(part*int64(width)*8/whole, int64(width)*8)
	cells = max(cells, 1)
	partial := []rune(eighths)[cells%8]
	text := strings.Repeat("█", int(cells/8))
	if cells%8 > 0 {
		text += string(partial)
	}
	return pad(text, width)
}

func extensionsOf(k inspect.KindFacts) string {
	var names []string
	for _, e := range k.Extensions[:min(len(k.Extensions), shownExtensions)] {
		names = append(names, typeName(e.Ext))
	}
	if more := len(k.Extensions) - shownExtensions + k.ExtensionsMore; more > 0 {
		names = append(names, "+"+siCount(int64(more)))
	}
	return strings.Join(names, " ")
}

// factsOf is a kind's headline facts.
func factsOf(k inspect.KindFacts, bytes bool) string {
	var parts []string
	if p := k.Pixels; p != nil && p.Decoded > 0 {
		dims := fmt.Sprintf("%d×%d", p.Max.Width, p.Max.Height)
		if p.Min != p.Max {
			dims = fmt.Sprintf("%d×%d to %s", p.Min.Width, p.Min.Height, dims)
		}
		parts = append(parts, dims)
	}
	if z := k.Zip; z != nil && z.Archives > 0 {
		parts = append(parts, siCount(int64(z.Entries))+" entries", byteSize(z.Unpacked, bytes)+" unpacked")
	}
	if w := k.Words; w != nil && w.Files > 0 {
		parts = append(parts, siCount(w.Words)+" "+unit(int(w.Words), "word", "words"))
	}
	if m := k.Markdown; m != nil && m.Links > 0 {
		parts = append(parts, siCount(int64(m.Links))+" "+unit(m.Links, "link", "links"))
	}
	if g := k.Go; g != nil {
		parts = append(parts, fmt.Sprintf("%d Go %s · %d %s", g.Modules, unit(g.Modules, "module", "modules"), g.Packages, unit(g.Packages, "package", "packages")))
	}
	return strings.Join(parts, " · ")
}

// hotLine names the top ranked files and the source that ranked them, cut to
// fit with the source kept.
func hotLine(a *activity.Result, width int, bytes bool) string {
	if a == nil || len(a.Top) == 0 {
		return ""
	}
	source := "(" + a.Source.String()
	switch {
	case a.Source == activity.SourceGit:
		source += ", " + siCount(int64(a.Commits)) + " " + unit(a.Commits, "commit", "commits")
	case a.Git == activity.GitCut || a.Git == activity.GitFailed || a.Git == activity.GitShallow:
		source += ", git " + a.Git.String()
	}
	source += ")"
	head := "hot  "
	room := width - tui.Cells(head) - tui.Cells(source) - 1
	var items []string
	used := 0
	for _, f := range a.Top {
		item := f.Path
		switch a.Source {
		case activity.SourceGit:
			item += " " + churnOf(f)
		case activity.SourceSize:
			item += " " + byteSize(f.Bytes, bytes)
		}
		cost := tui.Cells(item)
		if len(items) > 0 {
			cost += 3
		}
		if used+cost > room {
			if len(items) == 0 {
				items = append(items, cut(item, room))
			}
			break
		}
		items = append(items, item)
		used += cost
	}
	return head + strings.Join(items, " · ") + " " + source
}

// noteLine is one finding: its kind tag, quantity and what, and its two
// largest locations when the width allows.
func noteLine(n inspect.Note, cols noteColumns, width int, opts Options) string {
	quantity := noteCount(n, n.Quantity, opts.Bytes)
	line := right(quantity, cols.quantity) + "  " + pad(cut(n.What, cols.what), cols.what)
	if cols.tag > 0 {
		line = pad(n.Kind.String(), cols.tag) + line
	}
	if width >= detailWidth && len(n.Where) > 0 {
		var where []string
		for _, l := range n.Where[:min(len(n.Where), shownLocations)] {
			where = append(where, l.Path+" "+noteCount(n, l.Count, opts.Bytes))
		}
		if more := len(n.Where) - shownLocations + n.More; more > 0 {
			where = append(where, "+"+siCount(int64(more)))
		}
		if room := width - 2 - tui.Cells(line) - 2; room > 1 {
			return "  " + line + "  " + opts.Style.Dim(cut(strings.Join(where, " · "), room))
		}
	}
	return "  " + strings.TrimRight(line, " ")
}

func noteCount(n inspect.Note, count int64, bytes bool) string {
	if n.Unit == inspect.UnitBytes {
		return byteSize(count, bytes)
	}
	return siCount(count)
}

// churnOf is a ranked file's churn, `?` when a binary change left its lines
// unproven (architecture/activity.md).
func churnOf(f activity.Ranked) string {
	if f.Churn < 0 {
		return "?"
	}
	return siCount(f.Churn)
}
