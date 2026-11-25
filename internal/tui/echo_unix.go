//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package tui

import "golang.org/x/sys/unix"

// echoes are the local modes that write typed input back to the terminal.
const echoes = unix.ECHO | unix.ECHONL

// holdEcho clears the echo modes of the terminal on fd and returns the undo
// that sets back the ones it cleared, keeping any other change made since.
func holdEcho(fd int) (func(), bool) {
	t, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil || t.Lflag&echoes == 0 {
		return nil, false
	}
	was := t.Lflag & echoes
	t.Lflag &^= echoes
	if unix.IoctlSetTermios(fd, setTermios, t) != nil {
		return nil, false
	}
	return func() {
		now, err := unix.IoctlGetTermios(fd, getTermios)
		if err != nil {
			return
		}
		now.Lflag |= was
		_ = unix.IoctlSetTermios(fd, setTermios, now)
	}, true
}
