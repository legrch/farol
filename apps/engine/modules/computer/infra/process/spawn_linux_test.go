//go:build linux

package process

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// A program can choose its name, which stands before its state and its group.
func TestLivingMembersAreNotHiddenByTheirName(t *testing.T) {
	binary, err := os.ReadFile("/bin/sleep")
	must(t, err)
	path := filepath.Join(t.TempDir(), "a) Z 1 1 (")
	must(t, os.WriteFile(path, binary, 0o700))
	command := exec.Command(path, "600")
	command.Args[0] = "sleep"
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, command.Start())
	process := &nativeWatchdogProcess{command, syscall.Kill}
	if living, err := livingMembers(process.group()); err != nil || living != 1 {
		t.Error("not one living member", living, err)
	}
	must(t, command.Process.Kill())
	if !process.killed() {
		t.Error("the KILL was not seen")
	}
	if living, err := livingMembers(process.group()); err != nil || living != 0 {
		t.Error("a zombie lives", living, err)
	}
	must(t, process.Wait())
}
