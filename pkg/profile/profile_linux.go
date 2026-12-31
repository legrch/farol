package profile

import (
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// PhysicalPath reads the path the kernel holds for the open descriptor, so a
// renamed or relinked directory reports its present name and never the one it
// was opened by. Linux gives less than Darwin's F_GETPATH on one point: on a
// case-folding directory the kernel may answer with the spelling it was asked
// for. The case-sensitive filesystems Linux tests run on have no such aliases.
// This limit has to be closed before Linux becomes a product platform.
// An answer that does not fit the buffer may be cut short and is refused.
func (Native) PhysicalPath(fd int) (string, error) {
	var path [4097]byte
	n, err := unix.Readlink("/proc/self/fd/"+strconv.Itoa(fd), path[:])
	if err != nil {
		return "", IOFailure(err)
	}
	if n <= 0 || n >= len(path) {
		return "", Fail(Unavailable)
	}
	spelled := string(path[:n])
	// A removed directory still answers, with its old name and a suffix, where
	// Darwin fails with "no such file". No link count means it is removed; a
	// directory that really carries the suffix keeps its links.
	if strings.HasSuffix(spelled, " (deleted)") {
		var stat unix.Stat_t
		if err := unix.Fstat(fd, &stat); err != nil {
			return "", IOFailure(err)
		}
		if stat.Nlink == 0 {
			return "", IOFailure(unix.ENOENT)
		}
	}
	return spelled, nil
}

func flush(fd int) error {
	return unix.Fsync(fd)
}
