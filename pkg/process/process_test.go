//go:build darwin || linux

package process

import (
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// grouped starts a shell in a process group of its own.
func grouped(t *testing.T, script string) *exec.Cmd {
	t.Helper()
	command := exec.Command("/bin/sh", "-c", script)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if command.ProcessState == nil {
			_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
			_ = command.Wait()
		}
	})
	return command
}

func ends(command *exec.Cmd) <-chan struct{} {
	ended := make(chan struct{})
	go func() { Ends(command.Process.Pid); close(ended) }()
	return ended
}

func TestAnEndIsSeenAndTheChildIsNotReaped(t *testing.T) {
	command := grouped(t, "exit 3")
	if !Closes(ends(command), 5*time.Second) {
		t.Fatal("no end was seen")
	}
	if err := command.Wait(); err == nil || command.ProcessState.ExitCode() != 3 {
		t.Error("it was reaped before: ", err)
	}
}

func TestAStoppedChildHasNotEnded(t *testing.T) {
	command := grouped(t, "kill -STOP $$; exit 0")
	if Closes(ends(command), 300*time.Millisecond) {
		t.Error("a stopped child was taken as ended")
	}
}

func TestAGroupIsEmptyOnlyWithoutItsLastMember(t *testing.T) {
	// The leader leaves a child behind, which ends by itself in time.
	command := grouped(t, "sleep 10 & exit 0")
	group := command.Process.Pid
	if !Closes(ends(command), 5*time.Second) {
		t.Fatal("no end was seen")
	}
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}
	if Emptied(group, 100*time.Millisecond) {
		t.Error("a group with a member was empty")
	}
	_ = syscall.Kill(-group, syscall.SIGKILL)
	if !Emptied(group, 5*time.Second) {
		t.Error("a killed group was not empty")
	}
}
