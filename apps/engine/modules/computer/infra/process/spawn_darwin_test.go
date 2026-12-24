//go:build darwin

package process

import (
	"os/exec"
	"syscall"
	"testing"
)

// A disposable /bin/sh that only exits or signals itself.
func TestSpawnedChildGetsItsOwnGroupAndItsExitIsClassified(t *testing.T) {
	run := func(script string) exit {
		cmd := exec.Command("/bin/sh", "-c", script)
		if err := configure(cmd); err != nil || cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
			t.Fatal("child inherits the backend group", err)
		}
		_ = cmd.Run()
		if cmd.ProcessState == nil {
			t.Fatal("disposable shell did not run")
		}
		return exitDetails(cmd.ProcessState)
	}
	if got := run("exit 3"); got.Code == nil || *got.Code != 3 || got.Signal != 0 || !got.Waited {
		t.Fatal(got)
	}
	if got := run("kill -TERM $$"); got.Code != nil || got.Signal != int(syscall.SIGTERM) || !got.Waited {
		t.Fatal(got)
	}
}
