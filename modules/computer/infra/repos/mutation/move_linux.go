package mutation

import (
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// moveAside renames a file between two held directories and never replaces one.
func moveAside(from int, name string, to int) error {
	return descriptor.Rename(from, name, to, name, unix.RENAME_NOREPLACE)
}
