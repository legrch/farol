//go:build darwin

package task

import (
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

func filesystemStable(a, b unix.Stat_t) bool {
	return descriptor.Same(a, b) && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid && a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
