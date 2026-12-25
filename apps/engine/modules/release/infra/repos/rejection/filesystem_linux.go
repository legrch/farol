//go:build linux

package rejection

import (
	"github.com/legrch/farol/pkg/trace"
	"golang.org/x/sys/unix"
)

func metadata(s unix.Stat_t) fingerprint {
	return fingerprint{device: uint64(s.Dev), inode: s.Ino, mode: s.Mode, uid: s.Uid, gid: s.Gid, links: uint64(s.Nlink), size: s.Size, mtimeSec: s.Mtim.Sec, mtimeNano: s.Mtim.Nsec, ctimeSec: s.Ctim.Sec, ctimeNano: s.Ctim.Nsec}
}

// The production helper's native publication capability is Darwin-only. A desk
// build (pkg/trace) publishes over its disposable tree.
func nativeSupported() bool { return trace.On }
func publish(fd int, temp string) error {
	if !trace.On {
		return unix.ENOTSUP
	}
	return unix.Renameat2(fd, temp, fd, filename, unix.RENAME_NOREPLACE)
}
