//go:build darwin || linux

package walk

import (
	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

// Stable reports that a file is the same and has not changed.
func Stable(a, b unix.Stat_t) bool {
	return descriptor.Same(a, b) && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
