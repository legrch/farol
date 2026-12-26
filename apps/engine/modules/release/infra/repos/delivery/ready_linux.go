package delivery

import "golang.org/x/sys/unix"

// publishFresh creates exactly one name or leaves the existing offer intact.
func publishFresh(fd int, temporary string) error { return exclusive(fd, temporary, readyFile) }

func exclusive(fd int, temporary, target string) error {
	return unix.Renameat2(fd, temporary, fd, target, unix.RENAME_NOREPLACE)
}

func exchange(fd int, left, right string) error {
	return unix.Renameat2(fd, left, fd, right, unix.RENAME_EXCHANGE)
}
