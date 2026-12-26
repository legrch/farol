package delivery

import "golang.org/x/sys/unix"

// publishFresh creates exactly one name or leaves the existing offer intact.
func publishFresh(fd int, temporary string) error {
	return unix.RenameatxNp(fd, temporary, fd, readyFile, unix.RENAME_EXCL)
}
