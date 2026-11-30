package activity

import (
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

// logOf is `git log --numstat -z --format=%x01%H%x00%an` output: one commit
// per author, each with its numstat entries.
func logOf(commits ...[]string) string {
	var b strings.Builder
	for i, c := range commits {
		b.WriteString("\x01" + strings.Repeat("a", 39) + string(rune('0'+i)) + "\x00" + c[0] + "\x00")
		for j, e := range c[1:] {
			if j == 0 {
				b.WriteString("\n")
			}
			b.WriteString(e + "\x00")
		}
	}
	return b.String()
}

// TestParseReadsNumstatPaths proves the parser keeps every byte of a path that
// -z leaves unquoted (spaces, unicode, tabs and newlines), strips the root's
// prefix, drops paths outside it, counts a binary file as no lines, and folds
// a file's commits once per commit.
func TestParseReadsNumstatPaths(t *testing.T) {
	t.Parallel()
	out := logOf(
		[]string{"Ann", "3\t1\tsub/a b.go", "2\t0\tsub/ünï cödé.md", "1\t1\tsub/new\nline.txt", "-\t-\tsub/pic.png", "4\t4\tother/x.go"},
		[]string{"Ann", "5\t5\tsub/a b.go", "1\t0\tsub/tab\there.txt"},
		[]string{"Bob"},
	)
	got, err := parse(strings.NewReader(out), "sub/")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]*touch{
		"a b.go":        {churn: 14, commits: []int{0, 1}},
		"ünï cödé.md":   {churn: 2, commits: []int{0}},
		"new\nline.txt": {churn: 2, commits: []int{0}},
		"pic.png":       {binary: true, commits: []int{0}},
		"tab\there.txt": {churn: 1, commits: []int{1}},
	}
	if got.commits != 3 || got.bots != 0 || got.mass != 0 || !reflect.DeepEqual(got.files, want) {
		t.Fatalf("history = %d commits, files %+v; want 3 and %+v", got.commits, got.files, want)
	}
}

// TestParseSkipsBotsAndMassCommits proves a commit whose author ends in [bot]
// and a commit that touches more than MassFiles files are counted and skipped.
func TestParseSkipsBotsAndMassCommits(t *testing.T) {
	t.Parallel()
	mass := []string{"Ann"}
	for i := range MassFiles + 1 {
		mass = append(mass, "1\t0\tf"+strings.Repeat("x", i)+".go")
	}
	edge := []string{"Ann"}
	for i := range MassFiles {
		edge = append(edge, "1\t0\tg"+strings.Repeat("x", i)+".go")
	}
	out := logOf([]string{"dependabot[bot]", "9\t9\ta.go"}, mass, edge, []string{"Ann", "1\t1\ta.go"})
	got, err := parse(strings.NewReader(out), "")
	if err != nil {
		t.Fatal(err)
	}
	if got.commits != 2 || got.bots != 1 || got.mass != 1 || got.files["a.go"].churn != 2 || len(got.files) != MassFiles+1 {
		t.Fatalf("history = %d kept, %d bots, %d mass, a.go %+v, %d files; want 2, 1, 1, 2 lines and %d files",
			got.commits, got.bots, got.mass, got.files["a.go"], len(got.files), MassFiles+1)
	}
}

// TestParseReadsTheTokenAfterAMarkAsTheAuthor proves an author that starts
// with the commit mark cannot open a commit of its own: the bot is still a
// bot, its files are not charged to another commit, and only a mark with a
// full hash opens a commit.
func TestParseReadsTheTokenAfterAMarkAsTheAuthor(t *testing.T) {
	t.Parallel()
	out := logOf(
		[]string{"\x01dependabot[bot]", "500\t0\tsrc/a.go", "400\t0\tsrc/b.go"},
		[]string{"\x01" + strings.Repeat("f", 40), "2\t0\tsrc/d.go"},
		[]string{"Alice", "1\t0\tsrc/c.go"},
	)
	got, err := parse(strings.NewReader(out), "src/")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]*touch{"d.go": {churn: 2, commits: []int{0}}, "c.go": {churn: 1, commits: []int{1}}}
	if got.commits != 2 || got.bots != 1 || !reflect.DeepEqual(got.files, want) {
		t.Fatalf("history = %d kept, %d bots, files %+v; want 2, 1 and %+v", got.commits, got.bots, got.files, want)
	}
	sha256 := "\x01" + strings.Repeat("0", 64) + "\x00Ann\x00\n1\t1\ta.go\x00"
	if got, err := parse(strings.NewReader(sha256), ""); err != nil || got.files["a.go"] == nil {
		t.Fatalf("a SHA-256 mark = %+v, %v; want a.go read", got, err)
	}
	for name, out := range map[string]string{
		"a short hash":       "\x01aaaa\x00Ann\x00\n1\t1\ta.go\x00",
		"an upper-case hash": "\x01" + strings.Repeat("A", 40) + "\x00Ann\x00\n1\t1\ta.go\x00",
	} {
		if _, err := parse(strings.NewReader(out), ""); err == nil {
			t.Errorf("%s: read as a commit mark", name)
		}
	}
}

func TestParseRefusesWhatItDoesNotRead(t *testing.T) {
	t.Parallel()
	for name, out := range map[string]string{
		"no commit mark":      "3\t1\ta.go\x00",
		"no tabs":             logOf([]string{"Ann", "3 1 a.go"}),
		"a count that is not": logOf([]string{"Ann", "x\t1\ta.go"}),
		"a negative count":    logOf([]string{"Ann", "-3\t1\ta.go"}),
		"no path":             logOf([]string{"Ann", "3\t1\t"}),
	} {
		if _, err := parse(strings.NewReader(out), ""); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := parse(iotest.ErrReader(iotest.ErrTimeout), ""); err == nil {
		t.Error("a read failure: no error")
	}
	if got, err := parse(strings.NewReader(""), ""); err != nil || got.commits != 0 {
		t.Errorf("an empty log = %+v, %v; want no commit", got, err)
	}
}
