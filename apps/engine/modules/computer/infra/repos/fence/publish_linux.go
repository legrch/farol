package fence

import (
	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

// publish takes the mutation name only if no other owner holds it.
func publish(dir int, temporary, name string) error {
	return descriptor.Rename(dir, temporary, dir, name, unix.RENAME_NOREPLACE)
}
