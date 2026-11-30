package tui

import (
	"io"
	"sync"
)

// HoldEcho turns off out's terminal echo of typed keys while a live frame is
// drawn: a key pressed during a run, an Enter on the bottom row most of all,
// would otherwise move the cursor or scroll the screen under the frame, and
// the frame's top line would stay above the answer. The returned release
// turns the echo back on, once; a stream that is not a terminal, or whose
// echo is already off, is left alone (architecture/frame.md).
func HoldEcho(out io.Writer) (release func()) {
	f, ok := out.(interface{ Fd() uintptr })
	if !ok {
		return func() {}
	}
	undo, held := holdEcho(int(f.Fd()))
	if !held {
		return func() {}
	}
	var once sync.Once
	return func() { once.Do(undo) }
}
