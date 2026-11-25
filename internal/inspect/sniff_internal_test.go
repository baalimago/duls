package inspect

import (
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"
)

// classOf is the class the kind decision read from a MIME type before the
// sniffer was ported, when sniff called net/http.
func classOf(mime string) content {
	mime, _, _ = strings.Cut(mime, ";")
	switch {
	case mime == "image/png":
		return contentPNG
	case mime == "image/jpeg":
		return contentJPEG
	case mime == "image/gif":
		return contentGIF
	case strings.HasPrefix(mime, "image/"):
		return contentImage
	case strings.HasPrefix(mime, "video/"):
		return contentVideo
	case strings.HasPrefix(mime, "audio/"):
		return contentAudio
	case mime == "application/ogg":
		return contentOgg
	case mime == "application/pdf" || mime == "application/postscript":
		return contentDocument
	case mime == "application/zip":
		return contentZip
	case mime == "application/x-gzip" || mime == "application/x-rar-compressed":
		return contentArchive
	case strings.HasPrefix(mime, "text/"):
		return contentText
	case mime == "application/octet-stream":
		return contentUnknown
	}
	return contentNamed
}

// heads is a corpus of file heads around every signature: each pattern as it
// is, after whitespace, in another letter case, one byte short, with its last
// byte changed, and followed by text, binary bytes or a tag's end; mp4 boxes
// of every size and brand; and random heads, printable and not.
func heads() [][]byte {
	rng := rand.New(rand.NewPCG(4, 2))
	// net/http's signature literals, listed here rather than read from the
	// table under test, so a signature the port lost is still in the corpus.
	patterns := []string{
		"<!DOCTYPE HTML", "<HTML", "<HEAD", "<SCRIPT", "<IFRAME", "<H1", "<DIV", "<FONT", "<TABLE", "<A",
		"<STYLE", "<TITLE", "<B", "<BODY", "<BR", "<P", "<!--", "<!doctype html", "<html", "<p", "<?xml", "<?XML",
		"%PDF-", "%!PS-Adobe-", "\xfe\xff\x00\x00", "\xff\xfe\x00\x00", "\xef\xbb\xbf\x00", "\xef\xbb\xbfhello",
		"\x00\x00\x01\x00", "\x00\x00\x02\x00", "BM", "GIF87a", "GIF89a", "RIFF\x10\x20\x30\x40WEBPVP8 ",
		"\x89PNG\x0d\x0a\x1a\x0a", "\xff\xd8\xff", "FORM\x01\x02\x03\x04AIFF", "ID3", "OggS\x00",
		"MThd\x00\x00\x00\x06", "RIFF\xff\xff\xff\xffAVI ", "RIFF\x00\x00\x00\x00WAVE", "\x1a\x45\xdf\xa3",
		strings.Repeat("\x07", 34) + "LP", "\x00\x01\x00\x00", "OTTO", "ttcf", "wOFF", "wOF2",
		"\x1f\x8b\x08", "PK\x03\x04", "Rar!\x1a\x07\x00", "Rar!\x1a\x07\x01\x00", "\x00asm", "<svg",
	}
	tails := []string{"", " ", ">", "x", ">\x00\x01", " \x02", "x\x03", "\n# text\n", "\x00\x01\x02", "\x1b[0m", "\t\r\n\x0c", strings.Repeat("a", 600)}
	var out [][]byte
	for _, p := range patterns {
		variants := []string{p, " \t\n" + p, p[:len(p)-1], p[:len(p)-1] + "\x7f"}
		for _, v := range variants {
			for _, tail := range tails {
				out = append(out, []byte(v+tail))
			}
		}
	}
	for size := 8; size <= 44; size++ {
		for _, brands := range []string{"mp42isom", "isommp41", "heicmif1", "qt  qt  ", "mp4", ""} {
			box := []byte{0, 0, 0, byte(size)}
			box = append(box, "ftyp"+brands[:min(4, len(brands))]+"mp4x"+brands[min(4, len(brands)):]...)
			for len(box) < 48 {
				box = append(box, byte(rng.IntN(256)))
			}
			out = append(out, box, box[:size], box[:12])
		}
	}
	for range 4000 {
		head := make([]byte, rng.IntN(600))
		printable := rng.IntN(2) == 0
		for i := range head {
			if printable && rng.IntN(200) != 0 {
				head[i] = byte(0x20 + rng.IntN(0x5f))
			} else {
				head[i] = byte(rng.IntN(256))
			}
		}
		out = append(out, head)
	}
	return out
}

// TestContentOfMatchesNetHTTP proves the port decides every class exactly as
// net/http's DetectContentType did, so no kind decision changed when the
// tool stopped linking net/http (architecture/inspect.md).
func TestContentOfMatchesNetHTTP(t *testing.T) {
	t.Parallel()
	corpus := heads()
	for _, head := range corpus {
		if got, want := contentOf(head), classOf(http.DetectContentType(head)); got != want {
			t.Fatalf("contentOf(%q) = %d, want %d as net/http decides", head, got, want)
		}
	}
	if len(corpus) < 6000 {
		t.Fatalf("corpus of %d heads", len(corpus))
	}
}
