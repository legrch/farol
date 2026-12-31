package fence

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// A command that has ended is finished, also while what it left is being ended.
func TestAStopOfWhatACommandLeftStopsNoCommand(t *testing.T) {
	f := fenced(t)
	marker := fmt.Sprintf("8%06d", os.Getpid())
	t.Cleanup(func() {
		for _, pid := range alive(marker) {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
	})
	// The leftovers stay for two seconds, or longer than the engine waits.
	for _, row := range []struct {
		sweep string
		want  error
	}{{slowSweep, os.ErrProcessDone}, {lateSweep, ErrUnknown}} {
		p, stdout, _, err := f.start(t, `trap "" TERM; sleep `+marker+` & echo $$; exit 0`, row.sweep)
		if err != nil {
			t.Fatal(err)
		}
		// A number that is gone was reaped.
		eventually(t, "the command did not end", func() bool {
			var pid int
			_, err := fmt.Sscan(stdout.String(), &pid)
			return err == nil && unix.Kill(pid, 0) == unix.ESRCH
		})
		if len(alive(marker)) == 0 {
			t.Fatal(row.sweep, "nothing was left when the stop came")
		}
		if err := p.Kill(); !errors.Is(err, row.want) {
			t.Fatal(row.sweep, err)
		}
		result, err := p.Wait()
		if err != nil || !result.Exited || code(result) != 0 || result.Clean != (row.sweep == slowSweep) || result.Left != result.Clean {
			t.Fatalf("%s: %+v %v", row.sweep, result, err)
		}
		eventually(t, "a leftover outlived its command", func() bool { return len(alive(marker)) == 0 })
	}
}

// The supervisor's own time limit that runs out then is no stop either.
func TestTheBudgetOfAFinishedCommandChangesNothing(t *testing.T) {
	f := fenced(t)
	f.plan.Budget = 1500 * time.Millisecond
	marker := fmt.Sprintf("9%06d", os.Getpid())
	result, _, _ := f.run(t, `trap "" TERM; sleep `+marker+` & exit 0`, slowSweep)
	complete(t, result)
	if code(result) != 0 || !result.Left || len(alive(marker)) != 0 {
		t.Fatalf("%+v", result)
	}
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

// Every process of this command starts the next one and ends, so whoever looks
// at the table of processes sees numbers that are gone already.
func TestCancelEndsATreeThatKeepsForking(t *testing.T) {
	f := fenced(t)
	marker := fmt.Sprintf("storm-%d", os.Getpid())
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(f.work, "stop"), nil, 0o600) })
	f.plan.Arguments = []string{"--noprofile", "--norc", "-c",
		`trap '' TERM; hop() { [ -e stop ] && exit; hop & }; for i in 1 2 3 4 5 6 7 8; do hop & done; echo ready; while [ ! -e stop ]; do sleep 1; done`, marker}
	for range 3 {
		p, stdout, _, err := f.start(t, "")
		if err != nil {
			t.Fatal(err)
		}
		eventually(t, "no start", func() bool { return stdout.String() == "ready\n" })
		time.Sleep(200 * time.Millisecond)
		started := time.Now()
		if err := p.Kill(); err != nil {
			t.Fatal(err)
		}
		result, err := p.Wait()
		if err != nil {
			t.Fatal(err)
		}
		complete(t, result)
		if left := alive(marker); len(left) != 0 || time.Since(started) > patience {
			t.Fatal("left", left, time.Since(started))
		}
	}
}

func TestTheSupervisorOutlastsItsPatience(t *testing.T) {
	f := fenced(t)
	marker := fmt.Sprintf("7%06d", os.Getpid())
	t.Cleanup(func() {
		for _, pid := range alive(marker) {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
	})
	p, stdout, _, err := f.start(t, fmt.Sprintf(descendants, marker), lateSweep)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "no start", func() bool { return stdout.String() == "ready\n" && len(alive(marker)) >= 4 })
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	result, err := p.Wait()
	if err != nil || !result.Exited || result.Clean || result.Supervised {
		t.Fatalf("%+v %v", result, err)
	}
	supervisor := p.supervisor.Process.Pid
	if len(alive(marker)) == 0 || unix.Kill(supervisor, 0) != nil {
		t.Fatal("nothing was left to watch", alive(marker))
	}
	eventually(t, "a process outlived the supervisor's patience", func() bool { return len(alive(marker)) == 0 })
	eventually(t, "the engine did not reap the supervisor", func() bool { return unix.Kill(supervisor, 0) == unix.ESRCH })
}
