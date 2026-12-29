package descriptor

import (
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

// Rename is renameat2 of one name to one name against two pinned directories,
// for Linux, which is a test target. Linux has no counterpart of Darwin's
// RENAME_NOFOLLOW_ANY, but a rename never follows its last component, so one
// name against a pinned directory follows no link; anything longer is refused
// before the call. There is no fallback of two renames: a kernel or filesystem
// without the flag refuses with no effect. What a refusal means to the
// operation around it stays with the caller.
func Rename(from int, name string, to int, target string, flags uint) error {
	if !single(name) || !single(target) {
		return unix.EINVAL
	}
	return Unimplemented(unix.Renameat2(from, name, to, target, flags))
}

// MoveNew renames an entry from one pinned directory to a name in another,
// never over an entry that has that name, and follows no link. It is Rename
// with RENAME_NOREPLACE, so it takes one name on each side.
func MoveNew(from int, name string, to int, target string) error {
	return Rename(from, name, to, target, unix.RENAME_NOREPLACE)
}

// RenameNew gives an entry of a pinned directory another name in it, never over
// an entry that has that name, and follows no link.
func RenameNew(dir int, from, to string) error {
	return MoveNew(dir, from, dir, to)
}

func single(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.Contains(name, "/")
}

// Unimplemented reads the answer of a kernel without renameat2. A filesystem
// without a flag answers EINVAL or EOPNOTSUPP (Linux's ENOTSUP); such a kernel
// answers ENOSYS before it looks at either name, which is the same refusal.
func Unimplemented(err error) error {
	if errors.Is(err, unix.ENOSYS) {
		return unix.ENOTSUP
	}
	return err
}

// Exchange atomically swaps two entries in pinned directories.
func Exchange(from int, name string, to int, target string) error {
	return Rename(from, name, to, target, unix.RENAME_EXCHANGE)
}
