package filesystem

import (
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

// Linux is a test target. Its renameat2 has no counterpart of Darwin's
// RENAME_NOFOLLOW_ANY, but a rename never follows its last component, so one
// name against a pinned directory follows no link. Anything longer is refused
// before the call. A green Linux run is no evidence for a case-insensitive disk,
// where one directory entry answers to several spellings.
func renameExchange(from int, name string, to int, target string) error {
	return renamePinned(from, name, to, target, unix.RENAME_EXCHANGE)
}

func renameExclusive(from int, name string, to int, target string) error {
	return renamePinned(from, name, to, target, unix.RENAME_NOREPLACE)
}

// There is no fallback of two renames: a kernel or filesystem without the flag
// refuses the whole operation.
func renamePinned(from int, name string, to int, target string, flags uint) error {
	if !single(name) || !single(target) {
		return unix.EINVAL
	}
	return unimplemented(unix.Renameat2(from, name, to, target, flags))
}

func single(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.Contains(name, "/")
}

// A filesystem without the flag answers EINVAL or EOPNOTSUPP (Linux's ENOTSUP),
// which the callers already hold to be a refusal with no effect. A kernel without
// renameat2 answers ENOSYS before it looks at either name: the same refusal.
func unimplemented(err error) error {
	if errors.Is(err, unix.ENOSYS) {
		return unix.ENOTSUP
	}
	return err
}
