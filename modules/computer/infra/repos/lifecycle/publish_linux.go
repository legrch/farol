package lifecycle

import (
	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

// publish gives a written marker its name, and never over an entry that has it.
func publish(dir int, temporary, name string) error {
	return descriptor.Rename(dir, temporary, dir, name, unix.RENAME_NOREPLACE)
}
