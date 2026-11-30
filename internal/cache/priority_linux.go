package cache

import (
	"runtime"

	"golang.org/x/sys/unix"
)

// ioprioIdle is IOPRIO_CLASS_IDLE in the class bits of an I/O priority.
const ioprioIdle = 3 << 13

// lowerPriority pins the writer to its own thread and gives that thread the
// idle I/O class and the lowest CPU priority, so the scan's reads go first.
// Either call may be refused; the writer then runs as it is.
func lowerPriority() {
	runtime.LockOSThread()
	tid := unix.Gettid()
	_, _, _ = unix.Syscall(unix.SYS_IOPRIO_SET, 1, uintptr(tid), ioprioIdle)
	_ = unix.Setpriority(unix.PRIO_PROCESS, tid, 19)
}
