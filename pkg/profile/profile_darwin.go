//go:build darwin

package profile

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

func (Native) PhysicalPath(fd int) (string, error) {
	// F_GETPATH checks the kernel's physical spelling, including case/Unicode
	// aliases on Darwin. Do not normalize an alternate spelling into acceptance.
	// Darwin's path buffer is MAXPATHLEN (1024); longer inputs fail closed.
	var path [1024]byte
	// Pin before passing the address through FcntlInt's integer argument.
	var pinned runtime.Pinner
	pinned.Pin(&path[0])
	defer pinned.Unpin()
	_, err := unix.FcntlInt(uintptr(fd), unix.F_GETPATH, int(uintptr(unsafe.Pointer(&path[0]))))
	runtime.KeepAlive(&path)
	if err != nil {
		return "", IOFailure(err)
	}
	for i, c := range path {
		if c == 0 {
			if i == 0 {
				return "", Fail(Unavailable)
			}
			return string(path[:i]), nil
		}
	}
	return "", Fail(Unavailable)
}

// flush also empties the cache of the disk, which fsync does not do here. A
// volume that cannot is synced as far as it goes.
func flush(fd int) error {
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_FULLFSYNC, 0); err == nil {
		return nil
	}
	return unix.Fsync(fd)
}
