//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package tui

// holdEcho holds nothing on this platform: its console has no termios.
func holdEcho(int) (func(), bool) { return nil, false }
