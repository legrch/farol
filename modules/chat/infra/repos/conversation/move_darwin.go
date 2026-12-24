package conversation

import "golang.org/x/sys/unix"

// moveAside renames an entry within one directory, never over another.
func moveAside(directory int, from, to string) error {
	return unix.RenameatxNp(directory, from, directory, to, unix.RENAME_EXCL)
}
