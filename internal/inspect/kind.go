package inspect

import (
	"bytes"
	"strconv"

	"github.com/baalimago/duls/internal/role"
)

// Kind is what a file holds, read from its content (architecture/inspect.md).
// It is a second axis beside the role, which stays a function of the path.
type Kind uint8

const (
	Image Kind = iota
	Video
	Audio
	Document
	Archive
	Code
	Text
	Other
	// All tags a note whose files span more than one kind; no file has it.
	All
)

// Kinds is the number of file kinds; a Kind below All indexes an array of
// this length.
const Kinds = int(Other) + 1

var kindNames = [...]string{"image", "video", "audio", "document", "archive", "code", "text", "other", "all"}

func (k Kind) String() string {
	if int(k) >= len(kindNames) {
		return "kind(" + strconv.Itoa(int(k)) + ")"
	}
	return kindNames[k]
}

// format names a content layout the pass reads facts from.
type format uint8

const (
	formatNone format = iota
	formatPNG
	formatJPEG
	formatGIF
	formatZip
)

// sniff returns the kind of a file from its first bytes, its base name and its
// role, and the layout the pass can read facts from: the content decides, and
// the extension decides only where the content is ambiguous
// (architecture/inspect.md).
func sniff(head []byte, name string, r role.Role) (Kind, format) {
	ext := role.Ext(name)
	if len(head) == 0 {
		if kind, ok := byExtension[ext]; ok {
			return kind, formatNone
		}
		return textual(r), formatNone
	}
	if archiveMagic(head) {
		return Archive, formatNone
	}
	switch contentOf(head) {
	case contentPNG:
		return Image, formatPNG
	case contentJPEG:
		return Image, formatJPEG
	case contentGIF:
		return Image, formatGIF
	case contentImage:
		return Image, formatNone
	case contentVideo:
		return Video, formatNone
	case contentAudio:
		return Audio, formatNone
	case contentOgg:
		if ext == ".ogv" {
			return Video, formatNone
		}
		return Audio, formatNone
	case contentDocument:
		return Document, formatNone
	case contentZip:
		if officeExtensions[ext] {
			return Document, formatNone
		}
		return Archive, formatZip
	case contentArchive:
		return Archive, formatNone
	case contentText:
		if kind, ok := byExtension[ext]; ok && kind == Image {
			return Image, formatNone
		}
		return textual(r), formatNone
	case contentUnknown:
		if kind, ok := byExtension[ext]; ok {
			return kind, formatNone
		}
	}
	return Other, formatNone
}

// textual is the kind of text by its role: source, tests, generated and
// vendored files are code, and the rest is text.
func textual(r role.Role) Kind {
	switch r {
	case role.Source, role.Test, role.Generated, role.Vendored:
		return Code
	}
	return Text
}

// archiveMagic recognises the archive formats the sniffer's signatures do not
// name; some of their heads read as text.
func archiveMagic(head []byte) bool {
	for _, magic := range [][]byte{
		[]byte("BZh"),
		[]byte("\xfd7zXZ\x00"),
		[]byte("\x28\xb5\x2f\xfd"),
		[]byte("7z\xbc\xaf\x27\x1c"),
		[]byte("\x04\x22\x4d\x18"),
	} {
		if bytes.HasPrefix(head, magic) {
			return true
		}
	}
	return len(head) >= 262 && string(head[257:262]) == "ustar"
}

var officeExtensions = map[string]bool{
	".docx": true, ".xlsx": true, ".pptx": true, ".odt": true, ".ods": true,
	".odp": true, ".odg": true, ".epub": true,
}

// byExtension decides a kind only where the content does not: an empty file,
// an unrecognised binary, and SVG, which is text that draws an image.
var byExtension = map[string]Kind{
	".png": Image, ".jpg": Image, ".jpeg": Image, ".gif": Image, ".bmp": Image, ".webp": Image,
	".ico": Image, ".tif": Image, ".tiff": Image, ".heic": Image, ".heif": Image, ".avif": Image,
	".psd": Image, ".svg": Image, ".jxl": Image, ".raw": Image, ".dng": Image, ".cr2": Image,
	".nef": Image, ".arw": Image,
	".mp4": Video, ".m4v": Video, ".mov": Video, ".mkv": Video, ".webm": Video, ".avi": Video,
	".wmv": Video, ".flv": Video, ".mpg": Video, ".mpeg": Video, ".ogv": Video, ".3gp": Video,
	".mp3": Audio, ".m4a": Audio, ".aac": Audio, ".flac": Audio, ".wav": Audio, ".ogg": Audio,
	".opus": Audio, ".wma": Audio, ".aiff": Audio, ".mid": Audio, ".midi": Audio,
	".pdf": Document, ".doc": Document, ".docx": Document, ".xls": Document, ".xlsx": Document,
	".ppt": Document, ".pptx": Document, ".odt": Document, ".ods": Document, ".odp": Document,
	".odg": Document, ".epub": Document, ".ps": Document,
	".zip": Archive, ".tar": Archive, ".gz": Archive, ".tgz": Archive, ".bz2": Archive,
	".tbz2": Archive, ".xz": Archive, ".txz": Archive, ".zst": Archive, ".7z": Archive,
	".rar": Archive, ".lz4": Archive, ".cab": Archive, ".iso": Archive, ".jar": Archive,
	".apk": Archive, ".deb": Archive, ".rpm": Archive, ".dmg": Archive,
}
