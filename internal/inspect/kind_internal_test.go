package inspect

import (
	"math"
	"testing"

	"github.com/baalimago/duls/internal/role"
)

// TestSniffReadsContentFirst proves the content decides the kind, the
// extension decides only where the content is ambiguous, and text splits into
// code and text by role (architecture/inspect.md).
func TestSniffReadsContentFirst(t *testing.T) {
	t.Parallel()
	tar := make([]byte, 512)
	copy(tar[257:], "ustar\x0000")
	for _, tt := range []struct {
		name   string
		head   string
		kind   Kind
		layout format
	}{
		{"a.png", "\x89PNG\r\n\x1a\n", Image, formatPNG},
		{"a.jpg", "\xff\xd8\xff", Image, formatJPEG},
		{"a.gif", "GIF89a", Image, formatGIF},
		{"a.bmp", "BM", Image, formatNone},
		{"a.heic", "\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic", Image, formatNone},
		{"a.svg", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`, Image, formatNone},
		{"empty.png", "", Image, formatNone},
		{"a.mp4", "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom", Video, formatNone},
		{"a.mov", "\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00", Video, formatNone},
		{"a.mp3", "ID3\x03\x00", Audio, formatNone},
		{"a.ogg", "OggS\x00\x02", Audio, formatNone},
		{"a.ogv", "OggS\x00\x02", Video, formatNone},
		{"a.pdf", "%PDF-1.4\n", Document, formatNone},
		{"a.docx", "PK\x03\x04", Document, formatNone},
		{"a.doc", "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1", Document, formatNone},
		{"a.zip", "PK\x03\x04", Archive, formatZip},
		{"a.gz", "\x1f\x8b\x08", Archive, formatNone},
		{"a.xz", "\xfd7zXZ\x00\x00", Archive, formatNone},
		{"a.bz2", "BZh91AY", Archive, formatNone},
		{"a.zst", "\x28\xb5\x2f\xfd", Archive, formatNone},
		{"a.7z", "7z\xbc\xaf\x27\x1c", Archive, formatNone},
		{"noext", string(tar), Archive, formatNone},
		{"a.iso", "\x00\x00\x00\x00", Archive, formatNone},
		{"main.go", "package main\n", Code, formatNone},
		{"empty.go", "", Code, formatNone},
		{"page.html", "<html><body>", Code, formatNone},
		{"note.md", "<!-- c -->\n# x", Text, formatNone},
		{"note.md", "# title\n", Text, formatNone},
		{"data.xml", `<?xml version="1.0"?><a/>`, Text, formatNone},
		{"empty", "", Text, formatNone},
		{"blob", "\x00\x01\x02\x03", Other, formatNone},
		{"font.woff", "wOFF\x00\x01\x00\x00", Other, formatNone},
	} {
		kind, layout := sniff([]byte(tt.head), tt.name, role.Of(tt.name))
		if kind != tt.kind || layout != tt.layout {
			t.Errorf("sniff(%q, %q) = %v, %d; want %v, %d", tt.name, tt.head, kind, layout, tt.kind, tt.layout)
		}
	}
}

func TestTextualFollowsTheRole(t *testing.T) {
	t.Parallel()
	for r, want := range map[role.Role]Kind{
		role.Source: Code, role.Test: Code, role.Generated: Code, role.Vendored: Code,
		role.Docs: Text, role.Config: Text, role.Other: Text,
	} {
		if got := textual(r); got != want {
			t.Errorf("textual(%v) = %v, want %v", r, got, want)
		}
	}
}

func TestNamesOfKindsAndUnits(t *testing.T) {
	t.Parallel()
	for k, want := range map[Kind]string{
		Image: "image", Video: "video", Audio: "audio", Document: "document", Archive: "archive",
		Code: "code", Text: "text", Other: "other", All: "all", All + 1: "kind(9)",
	} {
		if got := k.String(); got != want {
			t.Errorf("Kind(%d) = %q, want %q", k, got, want)
		}
	}
	for u, want := range map[Unit]string{
		UnitBytes: "bytes", UnitLinks: "links", UnitTasks: "tasks", UnitNotes: "notes", UnitPackages: "packages", UnitPackages + 1: "unit",
	} {
		if got := u.String(); got != want {
			t.Errorf("Unit(%d) = %q, want %q", u, got, want)
		}
	}
}

func TestAddCappedSaturates(t *testing.T) {
	t.Parallel()
	if got := addCapped(math.MaxInt64-1, 5); got != math.MaxInt64 {
		t.Fatalf("addCapped = %d, want the cap", got)
	}
	if got := addCapped(1, 2); got != 3 {
		t.Fatalf("addCapped = %d, want 3", got)
	}
}

func TestDuplicatedInCountsTheCopies(t *testing.T) {
	t.Parallel()
	if one, two := duplicatedIn(1), duplicatedIn(2); one != "duplicated in 1 file" || two != "duplicated in 2 files" {
		t.Fatalf("duplicatedIn = %q, %q", one, two)
	}
}
