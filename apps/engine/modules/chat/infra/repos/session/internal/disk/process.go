//go:build darwin || linux

package disk

import (
	"errors"
	"math"

	"golang.org/x/sys/unix"
)

// Alive reports whether a process may still run. Only a process the kernel says
// does not exist is dead: one that cannot be signalled, or a number it cannot
// take, is alive.
func Alive(id int64) bool {
	return id > math.MaxInt32 || !errors.Is(unix.Kill(int(id), 0), unix.ESRCH)
}
