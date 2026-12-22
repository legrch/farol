package desktop

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// connectorParent holds every connector's private root. Linux is a test target;
// its shared temporary directory is /tmp, whatever TMPDIR says.
const connectorParent = "/tmp"

// /tmp is writable by every user, so only root's sticky directory keeps another
// user from replacing the connector's root below it.
func qualifiedConnectorParent() bool {
	info, err := os.Lstat(connectorParent)
	return err == nil && stickyRoot(info)
}

func systemPeer(fd int) (uint32, bool) { return peerUser(fd, getsockopt) }

// getsockopt keeps the length the kernel answered with, which x/sys drops.
func getsockopt(fd, level, opt int, value *unix.Ucred, size *uint32) error {
	_, _, errno := unix.Syscall6(unix.SYS_GETSOCKOPT, uintptr(fd), uintptr(level), uintptr(opt), uintptr(unsafe.Pointer(value)), uintptr(unsafe.Pointer(size)), 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// peerUser names the user at the other end of fd. A failed or short read names
// none.
func peerUser(fd int, read func(fd, level, opt int, value *unix.Ucred, size *uint32) error) (uint32, bool) {
	var credential unix.Ucred
	size := uint32(unix.SizeofUcred)
	if read(fd, unix.SOL_SOCKET, unix.SO_PEERCRED, &credential, &size) != nil || size != unix.SizeofUcred {
		return 0, false
	}
	return credential.Uid, true
}
