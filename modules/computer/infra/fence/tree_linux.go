package fence

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// children are the processes whose parent is this one. None of them can be
// reaped, and so no number reused, by anyone but the caller.
func children() []int {
	directory, err := os.Open("/proc")
	if err != nil {
		return nil
	}
	defer directory.Close()
	names, _ := directory.Readdirnames(-1)
	self := os.Getpid()
	var out []int
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + name + "/stat")
		if err != nil {
			continue
		}
		if parent, ok := parentOf(string(stat)); ok && parent == self {
			out = append(out, pid)
		}
	}
	return out
}

// sweep signals every direct child. It must run where the children are reaped.
func sweep(signal unix.Signal) {
	for _, pid := range children() {
		_ = unix.Kill(pid, signal)
	}
}
