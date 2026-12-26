package verification

import "golang.org/x/sys/unix"

// booted is what the kernel says of its own start, in milliseconds. It moves with
// the clock when that is set.
func booted() (int64, bool) {
	at, err := unix.SysctlTimeval("kern.boottime")
	if err != nil || at.Sec <= 0 {
		return 0, false
	}
	return at.Sec * 1000, true
}
