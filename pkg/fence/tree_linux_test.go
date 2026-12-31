package fence

import (
	"os/exec"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestChildrenAreTheDirectOnes(t *testing.T) {
	command := exec.Command("/bin/sh", "-c", "sleep 60 & wait")
	command.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Kill(-command.Process.Pid, unix.SIGKILL); _ = command.Wait() }()
	if !slices.Contains(children(), command.Process.Pid) {
		t.Fatal("a direct child was not found")
	}
	eventually(t, "the grandchild did not start", func() bool {
		count := 0
		for _, pid := range alive("60") {
			if slices.Contains(children(), pid) {
				t.Fatal("a grandchild counted as a child")
			}
			count++
		}
		return count > 0
	})
}
