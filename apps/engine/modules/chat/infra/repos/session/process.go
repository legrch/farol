//go:build darwin || linux

package session

import (
	"errors"
	"math"

	"golang.org/x/sys/unix"
)

// alive reports whether a process may still run. Only a process the kernel says
// does not exist is dead: one that cannot be signalled, or a number it cannot
// take, is alive.
func alive(id int64) bool {
	return id > math.MaxInt32 || !errors.Is(unix.Kill(int(id), 0), unix.ESRCH)
}
