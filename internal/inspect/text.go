package inspect

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"strings"
)

// prose is what one text file holds: its words, and for a markdown note its
// relative links inside the root, the broken ones, the ones a symlink on the
// way left unchecked, its open tasks, and the notes it links to
// (architecture/inspect.md).
type prose struct {
	words     int64
	links     int
	broken    int
	unchecked int
	tasks     int
	targets   []string
	// rels are the relative link destinations as written, before they are
	// joined to the note's directory: what a later run resolves again.
	rels []string
}

// target is what a link finds at its root-relative path.
type target uint8

const (
	// present: every component exists, and none is a symlink.
	present target = iota
	// missing: a component does not exist, or one before the last is not a
	// directory.
	missing
	// unchecked: a component is a symlink, or could not be read; the check
	// stops there and never leaves the root.
	unchecked
)

// resolver checks link targets inside one root, one component at a time.
func resolver(root *os.Root) func(rel string) target {
	return func(rel string) target {
		if root == nil {
			return unchecked
		}
		parts := strings.Split(rel, "/")
		for i := range parts {
			info, err := root.Lstat(strings.Join(parts[:i+1], "/"))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return missing
			case err != nil || info.Mode()&fs.ModeSymlink != 0:
				return unchecked
			case i < len(parts)-1 && !info.IsDir():
				return missing
			}
		}
		return present
	}
}

// reader reads one text file: words over the whole stream, and markdown
// structure line by line outside fenced code. A line longer than the buffer
// arrives in pieces; only its first piece can open a fence or a task.
type reader struct {
	links    func(rel string) target
	dir      string
	self     string
	markdown bool
	inWord   bool
	fence    string
	out      prose
}

func (r *reader) read(br *bufio.Reader) (prose, error) {
	first := true
	for {
		line, err := br.ReadSlice('\n')
		r.count(line)
		if r.markdown && len(line) > 0 {
			r.line(string(line), first)
		}
		first = !errors.Is(err, bufio.ErrBufferFull)
		switch {
		case err == nil || errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF):
			return r.out, nil
		default:
			return prose{}, err
		}
	}
}

// count adds the words of a chunk: a word is a run of bytes between ASCII
// whitespace, carried across chunk edges.
func (r *reader) count(chunk []byte) {
	for _, b := range chunk {
		space := b == ' ' || b == '\n' || b == '\t' || b == '\r' || b == '\v' || b == '\f'
		if !space && !r.inWord {
			r.out.words++
		}
		r.inWord = !space
	}
}

func (r *reader) line(line string, first bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if first {
		if marker := fenceMarker(trimmed); marker != "" {
			switch {
			case r.fence == "":
				r.fence = marker
			case strings.HasPrefix(marker, r.fence):
				r.fence = ""
			}
			return
		}
	}
	if r.fence != "" {
		return
	}
	if first && openTask(trimmed) {
		r.out.tasks++
	}
	text := withoutCode(line)
	if first && strings.HasPrefix(trimmed, "[") {
		if _, target, ok := strings.Cut(withoutCode(trimmed), "]:"); ok {
			r.link(target)
		}
	}
	for {
		i := strings.Index(text, "](")
		if i < 0 {
			return
		}
		text = text[i+2:]
		r.link(text)
	}
}

// link records one link destination: a relative path inside the root counts,
// it is broken when nothing exists at its target, and it is unchecked when a
// symlink stands on the way.
func (r *reader) link(dest string) {
	rel, ok := relative(destination(dest))
	if !ok {
		return
	}
	r.out.rels = append(r.out.rels, rel)
	r.out.resolve(r.links, r.dir, r.self, rel)
}

// resolve counts one relative link of the note self in dir: a link that
// leaves the root does not count, and one that stays is broken, unchecked, or
// a target.
func (p *prose) resolve(links func(rel string) target, dir, self, rel string) {
	joined := path.Clean(path.Join(dir, rel))
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return
	}
	p.links++
	switch links(joined) {
	case missing:
		p.broken++
	case unchecked:
		p.unchecked++
	default:
		if joined != self && isMarkdown(joined) {
			p.targets = append(p.targets, joined)
		}
	}
}

// relinked is the prose of a note an earlier run read: its words, tasks and
// links as they were, the links resolved again in this run, against this root
// and the tree as it is now (architecture/cache.md).
func relinked(words int64, tasks int, rels []string, links func(rel string) target, dir, self string) prose {
	p := prose{words: words, tasks: tasks, rels: rels}
	for _, rel := range rels {
		p.resolve(links, dir, self, rel)
	}
	return p
}

// destination is the link destination at the start of s: inside angle
// brackets, or up to the first space or closing parenthesis.
func destination(s string) string {
	s = strings.TrimLeft(s, " \t")
	if rest, ok := strings.CutPrefix(s, "<"); ok {
		if inside, _, closed := strings.Cut(rest, ">"); closed {
			return inside
		}
		return ""
	}
	if end := strings.IndexAny(s, " \t\r\n)"); end >= 0 {
		return s[:end]
	}
	return s
}

// relative returns a destination as a path when it names a file relative to
// the note: no scheme, no host, not absolute, not a fragment of the note.
func relative(dest string) (string, bool) {
	if dest == "" || dest[0] == '#' || dest[0] == '/' || hasScheme(dest) {
		return "", false
	}
	if i := strings.IndexAny(dest, "#?"); i >= 0 {
		dest = dest[:i]
	}
	if unescaped, err := url.PathUnescape(dest); err == nil {
		dest = unescaped
	}
	return dest, dest != ""
}

func hasScheme(dest string) bool {
	for i := 0; i < len(dest); i++ {
		c := dest[i]
		switch {
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		case i > 0 && c == ':':
			return true
		default:
			return false
		}
	}
	return false
}

// fenceMarker is the run of three or more backticks or tildes that opens or
// closes a fenced code block, or "".
func fenceMarker(trimmed string) string {
	for _, mark := range []byte{'`', '~'} {
		n := 0
		for n < len(trimmed) && trimmed[n] == mark {
			n++
		}
		if n >= 3 {
			return trimmed[:n]
		}
	}
	return ""
}

// openTask reports a list item that starts with an unchecked box.
func openTask(trimmed string) bool {
	if len(trimmed) < 5 || strings.IndexByte("-*+", trimmed[0]) < 0 || trimmed[1:5] != " [ ]" {
		return false
	}
	return len(trimmed) == 5 || strings.IndexByte(" \t\r\n", trimmed[5]) >= 0
}

// withoutCode drops inline code spans, whose brackets are not links.
func withoutCode(line string) string {
	if strings.IndexByte(line, '`') < 0 {
		return line
	}
	var b strings.Builder
	for {
		open := strings.IndexByte(line, '`')
		if open < 0 {
			b.WriteString(line)
			return b.String()
		}
		b.WriteString(line[:open])
		closing := strings.IndexByte(line[open+1:], '`')
		if closing < 0 {
			return b.String()
		}
		line = line[open+1+closing+1:]
	}
}

func isMarkdown(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown")
}

// entryNote reports a note a reader reaches by opening its directory, so no
// link has to point at it.
func entryNote(rel string) bool {
	switch strings.ToLower(path.Base(rel)) {
	case "readme.md", "readme.markdown", "index.md", "index.markdown":
		return true
	}
	return false
}
