package fence

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const descendants = `setsid sleep %[1]s & (setsid sleep %[1]s &) ; (trap '' TERM; setsid bash -c 'trap "" TERM; sleep %[1]s; :' &) ; echo ready; sleep %[1]s`

func TestCancelEndsEveryDescendant(t *testing.T) {
	f := fenced(t)
	marker := fmt.Sprintf("5%06d", os.Getpid())
	script := fmt.Sprintf(descendants, marker)
	p, stdout, _, err := f.start(t, script)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "no start", func() bool { return stdout.String() == "ready\n" && len(alive(marker)) >= 4 })
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	result, err := p.Wait()
	if err != nil || result.Signal != int(unix.SIGTERM) || result.Code != nil {
		t.Fatalf("%+v %v", result, err)
	}
	complete(t, result)
	if left := alive(marker); len(left) != 0 {
		t.Fatal("left", left)
	}
	if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Fatal("a second stop", err)
	}

	// Without the sweep the same command leaves processes, and says so.
	p, stdout, _, err = f.start(t, script, noSweep)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "no start", func() bool { return stdout.String() == "ready\n" && len(alive(marker)) >= 4 })
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	result, err = p.Wait()
	left := alive(marker)
	for _, pid := range left {
		_ = unix.Kill(pid, unix.SIGKILL)
	}
	if err != nil || result.Clean || result.Drained || !result.Exited || len(left) == 0 {
		t.Fatalf("the test would not notice: %+v %v %v", result, left, err)
	}
}

func TestAFinishedCommandLeavesNoBackgroundProcess(t *testing.T) {
	f := fenced(t)
	marker := fmt.Sprintf("6%06d", os.Getpid())
	started := time.Now()
	result, _, _ := f.run(t, "setsid sleep "+marker+" >/dev/null 2>&1 </dev/null & exit 3")
	complete(t, result)
	if code(result) != 3 || len(alive(marker)) != 0 || time.Since(started) > 10*time.Second {
		t.Fatal(result, alive(marker))
	}
}

func TestTheBudgetEndsACommandOfAStuckEngine(t *testing.T) {
	f := fenced(t)
	f.plan.Budget = 300 * time.Millisecond
	result, _, _ := f.run(t, "exec sleep 60")
	complete(t, result)
	if result.Signal != int(unix.SIGTERM) {
		t.Fatalf("%+v", result)
	}
}

func TestAStopAfterTheEndReportsTheEnd(t *testing.T) {
	f := fenced(t)
	p, _, _, err := f.start(t, "exit 0")
	if err != nil {
		t.Fatal(err)
	}
	<-p.ended
	if err := p.Kill(); !errors.Is(err, os.ErrProcessDone) {
		t.Fatal(err)
	}
	result, err := p.Wait()
	if err != nil {
		t.Fatal(err)
	}
	complete(t, result)
}

func TestTheHiddenModeNeedsTheEngine(t *testing.T) {
	image, err := os.Readlink("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"supervise", "stage", "other"} {
		// Another parent, then the right parent without the descriptors.
		for name, command := range map[string]*exec.Cmd{
			"shell": exec.Command("/bin/sh", "-c", `"$0" "$1" "$2"; exit $?`, image, Command, mode),
			"bare":  exec.Command(image, Command, mode),
		} {
			var failed *exec.ExitError
			if err := command.Run(); !errors.As(err, &failed) || failed.ExitCode() != 2 {
				t.Fatal(name, mode, err)
			}
		}
	}
	if Run([]string{"stage", "extra"}) != 2 || Run(nil) != 2 {
		t.Fatal("extra arguments reached the stage")
	}
}
