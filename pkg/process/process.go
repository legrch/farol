//go:build darwin || linux

// Package process sees the end of a child that was started in a process group of
// its own, and of that group. The child is not reaped until its group was
// signalled, so that the number of the group is nobody else's meanwhile.
package process

import (
	"errors"
	"syscall"
	"time"
	"unsafe"
)

// Ends waits until the child has ended, without reaping it.
func Ends(child int) {
	const byProcess, stopped = 1, 5 // P_PID and CLD_STOPPED, alike on Linux and macOS.
	for {
		var info [32]int32 // A siginfo_t: signal, errno and code come first.
		_, _, err := syscall.Syscall6(syscall.SYS_WAITID, byProcess, uintptr(child), uintptr(unsafe.Pointer(&info)),
			syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if err == syscall.EINTR || err == 0 && info[2] >= stopped {
			time.Sleep(10 * time.Millisecond) // macOS also answers for a stopped process.
			continue
		}
		return
	}
}

// Closes reports that ended closed within the bound.
func Closes(ended <-chan struct{}, bound time.Duration) bool {
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case <-ended:
		return true
	case <-timer.C:
		return false
	}
}

// Emptied waits until the group has no member. Its members were killed and are
// reaped by whoever adopts them, so only their end is waited for.
func Emptied(group int, bound time.Duration) bool {
	for end := time.Now().Add(bound); ; time.Sleep(5 * time.Millisecond) {
		if errors.Is(syscall.Kill(-group, 0), syscall.ESRCH) {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}
