package inspect

import (
	"bytes"
	"encoding/binary"
	"slices"
)

// sniffLen is the most of a file's head the sniffer reads.
const sniffLen = 512

// content is what a file's head holds, in the classes the kind decision reads
// (architecture/inspect.md).
type content uint8

const (
	// contentUnknown is a head no signature names and that holds a binary
	// byte: the extension decides.
	contentUnknown content = iota
	contentText
	contentPNG
	contentJPEG
	contentGIF
	contentImage
	contentVideo
	contentAudio
	contentOgg
	contentDocument
	contentZip
	contentArchive
	// contentNamed is a head a signature names that no kind holds: a font
	// or WebAssembly.
	contentNamed
)

// Ported from Go's net/http/sniff.go (DetectContentType, the WHATWG MIME
// Sniffing algorithm), keeping its signatures and their order, reduced to the
// classes above.
func contentOf(head []byte) content {
	if len(head) > sniffLen {
		head = head[:sniffLen]
	}
	ws := 0
	for ws < len(head) && isWS(head[ws]) {
		ws++
	}
	for _, r := range signatures {
		if r.sig.match(head, ws) {
			return r.is
		}
	}
	if slices.ContainsFunc(head[ws:], binaryByte) {
		return contentUnknown
	}
	return contentText
}

// signature matches a file's head; ws is the index of its first byte that is
// not whitespace.
type signature interface {
	match(head []byte, ws int) bool
}

type rule struct {
	sig signature
	is  content
}

// signatures are tried in order, and the first that matches decides; a head
// none matches is text unless it holds a binary byte.
var signatures = []rule{
	{htmlTag("<!DOCTYPE HTML"), contentText},
	{htmlTag("<HTML"), contentText},
	{htmlTag("<HEAD"), contentText},
	{htmlTag("<SCRIPT"), contentText},
	{htmlTag("<IFRAME"), contentText},
	{htmlTag("<H1"), contentText},
	{htmlTag("<DIV"), contentText},
	{htmlTag("<FONT"), contentText},
	{htmlTag("<TABLE"), contentText},
	{htmlTag("<A"), contentText},
	{htmlTag("<STYLE"), contentText},
	{htmlTag("<TITLE"), contentText},
	{htmlTag("<B"), contentText},
	{htmlTag("<BODY"), contentText},
	{htmlTag("<BR"), contentText},
	{htmlTag("<P"), contentText},
	{htmlTag("<!--"), contentText},
	{masked{pat: "<?xml", mask: "\xff\xff\xff\xff\xff", skipWS: true}, contentText},
	{exact("%PDF-"), contentDocument},
	{exact("%!PS-Adobe-"), contentDocument},

	{masked{pat: "\xfe\xff\x00\x00", mask: "\xff\xff\x00\x00"}, contentText},
	{masked{pat: "\xff\xfe\x00\x00", mask: "\xff\xff\x00\x00"}, contentText},
	{masked{pat: "\xef\xbb\xbf\x00", mask: "\xff\xff\xff\x00"}, contentText},

	{exact("\x00\x00\x01\x00"), contentImage},
	{exact("\x00\x00\x02\x00"), contentImage},
	{exact("BM"), contentImage},
	{exact("GIF87a"), contentGIF},
	{exact("GIF89a"), contentGIF},
	{masked{pat: "RIFF\x00\x00\x00\x00WEBPVP", mask: "\xff\xff\xff\xff\x00\x00\x00\x00\xff\xff\xff\xff\xff\xff"}, contentImage},
	{exact("\x89PNG\x0d\x0a\x1a\x0a"), contentPNG},
	{exact("\xff\xd8\xff"), contentJPEG},

	{masked{pat: "FORM\x00\x00\x00\x00AIFF", mask: "\xff\xff\xff\xff\x00\x00\x00\x00\xff\xff\xff\xff"}, contentAudio},
	{exact("ID3"), contentAudio},
	{exact("OggS\x00"), contentOgg},
	{exact("MThd\x00\x00\x00\x06"), contentAudio},
	{masked{pat: "RIFF\x00\x00\x00\x00AVI ", mask: "\xff\xff\xff\xff\x00\x00\x00\x00\xff\xff\xff\xff"}, contentVideo},
	{masked{pat: "RIFF\x00\x00\x00\x00WAVE", mask: "\xff\xff\xff\xff\x00\x00\x00\x00\xff\xff\xff\xff"}, contentAudio},
	{mp4Box{}, contentVideo},
	{exact("\x1a\x45\xdf\xa3"), contentVideo},

	{masked{pat: string(make([]byte, 34)) + "LP", mask: string(make([]byte, 34)) + "\xff\xff"}, contentNamed},
	{exact("\x00\x01\x00\x00"), contentNamed},
	{exact("OTTO"), contentNamed},
	{exact("ttcf"), contentNamed},
	{exact("wOFF"), contentNamed},
	{exact("wOF2"), contentNamed},

	{exact("\x1f\x8b\x08"), contentArchive},
	{exact("PK\x03\x04"), contentZip},
	{exact("Rar!\x1a\x07\x00"), contentArchive},
	{exact("Rar!\x1a\x07\x01\x00"), contentArchive},

	{exact("\x00asm"), contentNamed},
}

// exact matches a head that starts with it.
type exact string

func (e exact) match(head []byte, _ int) bool {
	return bytes.HasPrefix(head, []byte(e))
}

// masked matches a head whose first bytes, each ANDed with mask, are pat;
// skipWS starts the head at its first byte that is not whitespace.
type masked struct {
	pat, mask string
	skipWS    bool
}

func (m masked) match(head []byte, ws int) bool {
	if m.skipWS {
		head = head[ws:]
	}
	if len(head) < len(m.pat) {
		return false
	}
	for i := range len(m.pat) {
		if head[i]&m.mask[i] != m.pat[i] {
			return false
		}
	}
	return true
}

// htmlTag matches a head that opens, after whitespace, with the tag in any
// letter case, followed by a space or `>`.
type htmlTag string

func (h htmlTag) match(head []byte, ws int) bool {
	head = head[ws:]
	if len(head) < len(h)+1 {
		return false
	}
	for i := range len(h) {
		b, db := h[i], head[i]
		if 'A' <= b && b <= 'Z' {
			db &= 0xdf
		}
		if b != db {
			return false
		}
	}
	return head[len(h)] == ' ' || head[len(h)] == '>'
}

// mp4Box matches an ISO base media file whose ftyp box names an mp4 brand,
// the major brand or a compatible one.
type mp4Box struct{}

func (mp4Box) match(head []byte, _ int) bool {
	if len(head) < 12 {
		return false
	}
	size := int(binary.BigEndian.Uint32(head[:4]))
	if len(head) < size || size%4 != 0 || string(head[4:8]) != "ftyp" {
		return false
	}
	for at := 8; at < size; at += 4 {
		if at == 12 {
			continue
		}
		if string(head[at:at+3]) == "mp4" {
			return true
		}
	}
	return false
}

func isWS(b byte) bool {
	switch b {
	case '\t', '\n', '\x0c', '\r', ' ':
		return true
	}
	return false
}

// binaryByte is a control byte text never holds: the WHATWG binary data
// bytes, every C0 control but TAB, LF, FF, CR and ESC.
func binaryByte(b byte) bool {
	return b <= 0x08 || b == 0x0b || (0x0e <= b && b <= 0x1a) || (0x1c <= b && b <= 0x1f)
}
