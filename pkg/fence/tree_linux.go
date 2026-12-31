package fence

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// listed are the direct children as the kernel keeps them for each thread. It
// is one short read, so a tree that forks all the time cannot outrun it. A
// kernel built without the list answers nothing.
func listed() []int {
	lists, _ := filepath.Glob("/proc/self/task/*/children")
	var out []int
	for _, list := range lists {
		data, _ := os.ReadFile(list)
		for _, field := range strings.Fields(string(data)) {
			if pid, err := strconv.Atoi(field); err == nil {
				out = append(out, pid)
			}
		}
	}
	return out
}

// children are the processes whose parent is this one, from the whole table.
// None of them can be reaped, and so no number reused, by anyone but the caller.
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

// sweep signals every direct child once and reports whether there was one that
// had not been signalled. It must run where the children are reaped, which
// takes each of them out of done again.
func sweep(signal unix.Signal, done map[int]bool) bool {
	for _, find := range []func() []int{listed, children} {
		moved := false
		for _, pid := range find() {
			if !done[pid] {
				done[pid], moved = true, true
				_ = unix.Kill(pid, signal)
			}
		}
		if moved {
			return true
		}
	}
	return false
}

// stageName is what the stage calls itself. The kernel gives a process another
// name when it becomes a program, and keeps that name after its end.
const stageName = "farol-stage"

// became reports that the unreaped child runs, or ended as, another program
// than the stage. Without proof it says no.
func became(child int) bool {
	directory := "/proc/" + strconv.Itoa(child)
	if self, err := os.Stat("/proc/self/exe"); err != nil {
		return false
	} else if image, err := os.Stat(directory + "/exe"); err == nil {
		return !os.SameFile(self, image)
	}
	// An ended process has no image any more.
	name, err := os.ReadFile(directory + "/comm")
	return err == nil && strings.TrimSpace(string(name)) != stageName
}
