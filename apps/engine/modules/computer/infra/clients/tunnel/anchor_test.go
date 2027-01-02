//go:build unix

package tunnel

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// The loss of the owner closes the anchor's input, which ends its whole group,
// a member that ignores TERM included.
func TestAnchorEndsItsGroupWhenItsOwnerIsLost(t *testing.T) {
	h := newHarness(t, "orphan")
	read, write, err := os.Pipe()
	must(t, err)
	defer read.Close()
	anchor := exec.Command(h.supervisor.config.Anchor[0], anchorMode, h.start.Executable.Path,
		"run", "--health.url-file", h.root+"/health.url")
	anchor.Dir, anchor.ExtraFiles = h.root, []*os.File{write}
	anchor.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	owner, err := anchor.StdinPipe()
	must(t, err)
	must(t, anchor.Start())
	must(t, write.Close())
	// The group number is this test's only until it has waited for the anchor.
	waited := false
	defer func() {
		if !waited {
			_ = syscall.Kill(-anchor.Process.Pid, syscall.SIGKILL)
			_ = anchor.Wait()
		}
	}()
	var grandchild int
	if !eventually(func() bool {
		_, err := os.Stat(h.root + "/health.url")
		grandchild, _ = h.pid("grandchild.pid")
		return err == nil
	}) {
		t.Fatal("no client")
	}
	// The group's TERM does not end the anchor.
	must(t, syscall.Kill(-anchor.Process.Pid, syscall.SIGTERM))
	line, err := bufio.NewReader(read).ReadString('\n')
	must(t, err)
	if line != "signal SIGTERM\n" || gone(anchor.Process.Pid) || gone(grandchild) {
		t.Fatalf("report %q", line)
	}
	must(t, owner.Close())
	// End of file also proves that no client or member kept the report open.
	if _, err := io.ReadAll(read); err != nil {
		t.Fatal(err)
	}
	var exited *exec.ExitError
	waited = true
	if err := anchor.Wait(); !errors.As(err, &exited) || exited.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal(err)
	}
	if !eventually(func() bool { return gone(-anchor.Process.Pid) && gone(grandchild) }) {
		t.Fatal("members remain")
	}
}

// Anywhere but at the head of its own group the anchor would kill its caller's.
func TestAnchorRefusesToRunInSomeoneElsesGroup(t *testing.T) {
	self, err := os.Executable()
	must(t, err)
	// A shell leads a disposable group, so that a broken check ends only that.
	shell := exec.Command("/bin/sh", "-c", `"$0" "$1" /bin/sleep 30; echo $?`, self, anchorMode)
	shell.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output, err := shell.Output()
	must(t, err)
	if string(output) != "2\n" {
		t.Fatalf("output %q", output)
	}
	if Anchor(nil) != 2 {
		t.Fatal("ran without a command")
	}
}

func TestProgramRefusesAnUnresolvedExecutable(t *testing.T) {
	if got := program(func() (string, error) { return "/partial", os.ErrNotExist }); got != "" {
		t.Fatal(got)
	}
	if got := program(func() (string, error) { return "/engine", nil }); got != "/engine" {
		t.Fatal(got)
	}
}

func TestSpawnLeadsAGroupAndReportsTheClientsEnd(t *testing.T) {
	h := newHarness(t, "exit")
	started, err := h.supervisor.system.spawn(h.supervisor.config.Anchor,
		h.supervisor.command(h.start.Executable.Path, []string{"run"}, 0))
	must(t, err)
	defer func() {
		_ = syscall.Kill(-started.Group, syscall.SIGKILL)
		<-started.Ended
		if anchor := started.Reap(); !anchor.Exited || anchor.Signal != "SIGKILL" {
			t.Errorf("anchor: %+v", anchor)
		}
	}()
	group, err := syscall.Getpgid(started.Group)
	must(t, err)
	if group != started.Group {
		t.Fatalf("anchor %d in group %d", started.Group, group)
	}
	exit := <-started.Reports
	if !exit.Exited || exit.Code == nil || *exit.Code != 3 {
		t.Fatalf("report: %+v", exit)
	}
	select {
	case <-started.Ended:
		t.Fatal("the anchor ended with its client")
	default:
	}
}
