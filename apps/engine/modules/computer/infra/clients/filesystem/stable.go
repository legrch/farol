//go:build darwin || linux

package filesystem

import (
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

func stable(a, b unix.Stat_t) bool {
	return descriptor.Same(a, b) && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
