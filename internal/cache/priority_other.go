//go:build !linux

package cache

// lowerPriority does nothing on this platform: it has no per-thread I/O class.
func lowerPriority() {}
