package descriptor

import "golang.org/x/sys/unix"

// MoveNew renames an entry from one pinned directory to a name in another,
// never over an entry that has that name, and follows no link.
func MoveNew(from int, name string, to int, target string) error {
	return unix.RenameatxNp(from, name, to, target, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
}

// RenameNew gives an entry of a pinned directory another name in it, never over
// an entry that has that name, and follows no link.
func RenameNew(dir int, from, to string) error {
	return MoveNew(dir, from, dir, to)
}

// Exchange atomically swaps two entries in pinned directories.
func Exchange(from int, name string, to int, target string) error {
	return unix.RenameatxNp(from, name, to, target, unix.RENAME_SWAP)
}
