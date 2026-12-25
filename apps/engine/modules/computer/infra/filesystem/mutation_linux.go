package filesystem

import (
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// Linux is a test target. The rename takes one name against a pinned directory
// and refuses with no effect where the flag is missing, which the callers hold
// to be a refusal. A green Linux run is no evidence for a case-insensitive disk,
// where one directory entry answers to several spellings.
func renameExchange(from int, name string, to int, target string) error {
	return descriptor.Rename(from, name, to, target, unix.RENAME_EXCHANGE)
}

func renameExclusive(from int, name string, to int, target string) error {
	return descriptor.Rename(from, name, to, target, unix.RENAME_NOREPLACE)
}
