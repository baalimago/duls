package inspect

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"math"
	"os"
	"syscall"

	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

// op is what a worker does with one file.
type op uint8

const (
	// opRead sniffs the kind and reads the kind's facts.
	opRead op = iota
	// opHash sums the whole content of a file whose size collides.
	opHash
)

// job is one file a worker opens. Its witness is the listing's, so a file
// that changed since is never read as the file the listing saw. Paired, tests
// and source are the listing's Go test facts: a test file names this source
// file, the directory holds a test file, and the source this test file names.
type job struct {
	op      op
	path    string
	rel     string
	dir     string
	name    string
	size    int64
	witness scan.Witness
	role    role.Role
	paired  bool
	tests   bool
	source  string
	// cached is what the store held for the file with this witness, nil when
	// it held nothing (architecture/cache.md).
	cached *FileFacts
}

// status is how one job ended.
type status uint8

const (
	// done: every fact of the outcome is whole.
	done status = iota
	// vanished: the file is gone, no longer a regular file, or changed since
	// the listing; it holds no fact.
	vanished
	// unreadable: the open was refused or a read failed; it holds no fact.
	unreadable
	// ioFailed: the open, a read or the close failed with EIO, a failing
	// disk; it holds no fact and counts in IOErrors, apart from unreadable.
	ioFailed
	// aborted: the pass ended while the job ran; it is never folded.
	aborted
)

// outcome is everything one job proved, folded all at once or not at all.
type outcome struct {
	job
	status   status
	kind     Kind
	decoded  bool
	pixels   Dimensions
	zipped   bool
	entries  int
	unpacked int64
	read     bool
	prose    prose
	sum      [sha256.Size]byte
}

var errAborted = errors.New("inspect aborted")

// worker owns its reusable buffers; it never touches the pass's state.
type worker struct {
	links func(rel string) target
	opts  Options
	head  []byte
	chunk []byte
	br    *bufio.Reader
}

func newWorker(links func(string) target, opts Options) *worker {
	return &worker{
		links: links,
		opts:  opts,
		head:  make([]byte, sniffLen),
		chunk: make([]byte, chunkSize),
		br:    bufio.NewReaderSize(nil, chunkSize),
	}
}

// run handles one job per receive until the orchestrator closes jobs. The
// outcome channel holds one slot per worker, so a send never blocks after the
// orchestrator stops receiving.
func (w *worker) run(ctx context.Context, jobs <-chan job, outs chan<- outcome) {
	for j := range jobs {
		outs <- w.do(ctx, j)
	}
}

// do runs one job. A failure is a fact of the outcome, never an error: a file
// that is gone or swapped is vanished, and a refused open or a failed read or
// close is unreadable (architecture/inspect.md).
func (w *worker) do(ctx context.Context, j job) outcome {
	out := outcome{job: j}
	file, err := w.opts.Open(j.path)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			out.status = aborted
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, scan.ErrNotRegular):
			out.status = vanished
		case errors.Is(err, syscall.EIO):
			out.status = ioFailed
		default:
			out.status = unreadable
		}
		return out
	}
	err = w.within(ctx, file, &out)
	closeErr := file.Close()
	switch {
	case errors.Is(err, errAborted) || ctx.Err() != nil:
		return outcome{job: j, status: aborted}
	case errors.Is(err, syscall.EIO) || errors.Is(closeErr, syscall.EIO):
		return outcome{job: j, status: ioFailed}
	case err != nil || closeErr != nil:
		return outcome{job: j, status: unreadable}
	}
	return out
}

// within reads an open file between two witnesses: a file that changed before
// or during the read is vanished, and its facts are dropped.
func (w *worker) within(ctx context.Context, file *os.File, out *outcome) error {
	if !w.unchanged(file, out.witness) {
		out.status = vanished
		return nil
	}
	src := ctxReaderAt{ctx: ctx, r: file}
	var err error
	if out.op == opHash {
		err = w.hash(src, out)
	} else {
		err = w.inspect(src, out)
	}
	if err != nil {
		return err
	}
	if !w.unchanged(file, out.witness) {
		*out = outcome{job: out.job, status: vanished}
	}
	return nil
}

func (w *worker) unchanged(file *os.File, witness scan.Witness) bool {
	info, err := file.Stat()
	return err == nil && scan.WitnessOf(info) == witness
}

func (w *worker) sniffed(src io.ReaderAt, out *outcome) (format, error) {
	n, err := src.ReadAt(w.head[:min(int64(len(w.head)), out.size)], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return formatNone, err
	}
	kind, layout := sniff(w.head[:n], out.name, out.role)
	out.kind = kind
	return layout, nil
}

func (w *worker) inspect(src io.ReaderAt, out *outcome) error {
	layout, err := w.sniffed(src, out)
	if err != nil {
		return err
	}
	switch layout {
	case formatPNG, formatJPEG, formatGIF:
		w.br.Reset(io.NewSectionReader(src, 0, out.size))
		config, err := decodeConfig(layout, w.br)
		if errors.Is(err, errAborted) {
			return err
		}
		if err == nil {
			out.decoded, out.pixels = true, Dimensions{Width: config.Width, Height: config.Height}
		}
	case formatZip:
		archive, err := zip.NewReader(src, out.size)
		if errors.Is(err, errAborted) {
			return err
		}
		if archive != nil && (err == nil || errors.Is(err, zip.ErrInsecurePath)) {
			out.zipped, out.entries = true, len(archive.File)
			for _, f := range archive.File {
				out.unpacked = addCapped(out.unpacked, f.UncompressedSize64)
			}
		}
	}
	if out.kind != Text || (w.opts.Large > 0 && out.size >= w.opts.Large) {
		return nil
	}
	w.br.Reset(io.NewSectionReader(src, 0, out.size))
	text := reader{links: w.links, dir: out.dir, self: out.rel, markdown: isMarkdown(out.name)}
	facts, err := text.read(w.br)
	if err != nil {
		return err
	}
	out.read, out.prose = true, facts
	return nil
}

func (w *worker) hash(src io.ReaderAt, out *outcome) error {
	if _, err := w.sniffed(src, out); err != nil {
		return err
	}
	sum := sha256.New()
	if _, err := io.CopyBuffer(sum, onlyReader{io.NewSectionReader(src, 0, out.size)}, w.chunk); err != nil {
		return err
	}
	sum.Sum(out.sum[:0])
	return nil
}

// decodeConfig reads an image's header for its dimensions, never its pixels.
func decodeConfig(layout format, r io.Reader) (image.Config, error) {
	switch layout {
	case formatPNG:
		return png.DecodeConfig(r)
	case formatJPEG:
		return jpeg.DecodeConfig(r)
	default:
		return gif.DecodeConfig(r)
	}
}

// addCapped adds an entry's declared size without overflowing.
func addCapped(total int64, size uint64) int64 {
	if size > uint64(math.MaxInt64-total) {
		return math.MaxInt64
	}
	return total + int64(size)
}

// ctxReaderAt checks the pass's context before every read, so a worker exits
// between chunks once the pass ends.
type ctxReaderAt struct {
	ctx context.Context
	r   io.ReaderAt
}

func (c ctxReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if c.ctx.Err() != nil {
		return 0, errAborted
	}
	return c.r.ReadAt(p, off)
}

// onlyReader hides every method but Read, so io.CopyBuffer uses the worker's
// buffer.
type onlyReader struct{ io.Reader }
