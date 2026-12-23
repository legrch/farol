package folder

import (
	"bytes"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// canonical asks the kernel for the path of what stands at root. It follows
// links and answers the spelling on disk, which a case-insensitive volume does
// not otherwise disclose.
func canonical(root string) (string, error) {
	fd, err := unix.Open(root, unix.O_EVTONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = unix.Close(fd) }()
	var path [unix.PathMax]byte
	var pinned runtime.Pinner
	pinned.Pin(&path[0])
	defer pinned.Unpin()
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETPATH, int(uintptr(unsafe.Pointer(&path[0])))); err != nil {
		return "", err
	}
	end := bytes.IndexByte(path[:], 0)
	if end < 0 {
		return "", unix.ENAMETOOLONG
	}
	return string(path[:end]), nil
}
