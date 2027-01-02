package fence

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// install puts the filter on this thread and returns the descriptor on which
// the supervisor receives the notified calls.
func install(filter []instruction) (int, error) {
	if len(filter) == 0 || len(filter) > unix.BPF_MAXINSNS {
		return -1, unix.EINVAL
	}
	table := unix.SockFprog{
		Len:    uint16(len(filter)),
		Filter: (*unix.SockFilter)(unsafe.Pointer(&filter[0])),
	}
	listener, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_NEW_LISTENER, uintptr(unsafe.Pointer(&table)))
	runtime.KeepAlive(filter)
	if errno != 0 {
		return -1, errno
	}
	return int(listener), nil
}
