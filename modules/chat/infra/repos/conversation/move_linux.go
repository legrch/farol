package conversation

import (
	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

// moveAside renames an entry within one directory, never over another.
func moveAside(directory int, from, to string) error {
	return descriptor.Rename(directory, from, directory, to, unix.RENAME_NOREPLACE)
}
