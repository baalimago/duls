package activity

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// touch is what the kept commits did to one file: the lines they added and
// deleted, whether a binary change left those lines unproven, and the indexes
// of the commits, ascending.
type touch struct {
	churn   int64
	binary  bool
	commits []int
}

// history is what one git log proved, by path below the root.
type history struct {
	commits int
	bots    int
	mass    int
	files   map[string]*touch
}

// change is one numstat entry: the lines a commit added plus deleted in one
// file, unproven for a binary file, whose numstat counts no lines.
type change struct {
	path   string
	lines  int64
	binary bool
}

// commitMark opens every commit in the log's format: --format=%x01%H%x00%an.
const commitMark = '\x01'

// mark reports a token that opens a commit: commitMark and a full SHA-1 or
// SHA-256 hash, 40 or 64 lower-case hex digits. Nothing else is a mark, so an
// author or a path that starts with commitMark cannot open a commit.
func mark(token []byte) bool {
	if len(token) != 41 && len(token) != 65 || token[0] != commitMark {
		return false
	}
	for _, c := range token[1:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// parse reads `git log --numstat -z` output in the format commitMark, the
// hash, NUL, the author name, one token at a time, and never holds more than
// one commit. The token after a mark is the author, whatever it holds. prefix
// is the root's path below the work tree; a path outside it is dropped.
func parse(r io.Reader, prefix string) (history, error) {
	h := history{files: map[string]*touch{}}
	br := bufio.NewReaderSize(r, 64<<10)
	var current []change
	var author string
	open, named := false, false
	flush := func() {
		if open {
			h.keep(author, current)
		}
		current = current[:0]
	}
	for {
		token, err := br.ReadBytes(0)
		if len(token) > 0 && token[len(token)-1] == 0 {
			token = token[:len(token)-1]
		}
		switch {
		case len(token) == 0 && err != nil:
		case open && !named:
			author, named = string(token), true
		case mark(token):
			flush()
			open, named, author = true, false, ""
		case !open:
			return history{}, fmt.Errorf("activity: parse: output before the first commit")
		default:
			c, ok, perr := numstat(token, prefix)
			if perr != nil {
				return history{}, perr
			}
			if ok {
				current = append(current, c)
			}
		}
		if errors.Is(err, io.EOF) {
			flush()
			return h, nil
		}
		if err != nil {
			return history{}, fmt.Errorf("activity: parse: %w", err)
		}
	}
}

// numstat parses one numstat token, "added TAB deleted TAB path", with the one
// newline git writes before a commit's first entry. It reports false for an
// empty token and a path outside the root.
func numstat(token []byte, prefix string) (change, bool, error) {
	token = bytes.TrimPrefix(token, []byte("\n"))
	if len(token) == 0 {
		return change{}, false, nil
	}
	added, rest, ok1 := bytes.Cut(token, []byte("\t"))
	deleted, path, ok2 := bytes.Cut(rest, []byte("\t"))
	if !ok1 || !ok2 || len(path) == 0 {
		return change{}, false, fmt.Errorf("activity: parse: numstat entry %q", token)
	}
	rel, inside := strings.CutPrefix(string(path), prefix)
	if string(added) == "-" && string(deleted) == "-" {
		return change{path: rel, binary: true}, inside && rel != "", nil
	}
	a, err := lines(added)
	if err != nil {
		return change{}, false, err
	}
	d, err := lines(deleted)
	if err != nil {
		return change{}, false, err
	}
	if !inside || rel == "" {
		return change{}, false, nil
	}
	return change{path: rel, lines: a + d}, true, nil
}

// lines is one numstat count of a text file.
func lines(field []byte) (int64, error) {
	n, err := strconv.ParseInt(string(field), 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("activity: parse: line count %q", field)
	}
	return n, nil
}

// keep folds one commit: a bot's commit and a commit that touches more than
// MassFiles files below the root are counted and skipped.
func (h *history) keep(author string, changes []change) {
	switch {
	case strings.HasSuffix(author, "[bot]"):
		h.bots++
		return
	case len(changes) > MassFiles:
		h.mass++
		return
	}
	index := h.commits
	h.commits++
	for _, c := range changes {
		t := h.files[c.path]
		if t == nil {
			t = &touch{}
			h.files[c.path] = t
		}
		t.churn += c.lines
		t.binary = t.binary || c.binary
		if n := len(t.commits); n == 0 || t.commits[n-1] != index {
			t.commits = append(t.commits, index)
		}
	}
}
