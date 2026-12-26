package sweep

import "golang.org/x/sys/unix"

// move renames in one folder and never replaces what has the new name.
func move(dir int, from, to string) error {
	return unix.Renameat2(dir, from, dir, to, unix.RENAME_NOREPLACE)
}
