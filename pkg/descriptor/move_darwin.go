package descriptor

import "golang.org/x/sys/unix"

// RenameNew gives an entry of a pinned directory another name in it, never over
// an entry that has that name, and follows no link.
func RenameNew(dir int, from, to string) error {
	return unix.RenameatxNp(dir, from, dir, to, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
}
