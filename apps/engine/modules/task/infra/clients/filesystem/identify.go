//go:build unix

package filesystem

import (
	"context"
	"os"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"golang.org/x/sys/unix"
)

// Identify reads the file through one descriptor. The descriptor and the name
// must say the same before and after.
func (Executables) Identify(ctx context.Context, path string) codex.Identified {
	// Not blocking: a name swapped for a pipe must not hold the read.
	descriptor, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return codex.Identified{Refusal: codex.Unreadable}
	}
	file := os.NewFile(uintptr(descriptor), path)
	defer file.Close()
	return read(ctx, file, path)
}
