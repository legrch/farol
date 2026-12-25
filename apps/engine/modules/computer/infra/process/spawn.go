//go:build unix

package process

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"golang.org/x/sys/unix"
)

type nativeWatchdogProcess struct{ command *exec.Cmd }

// startWatchdog starts one watchdog, the engine's image at path in its closed
// mode, as the leader of a new group and with one end of a socket pair.
func startWatchdog(ctx context.Context, path, cwd string, check func() error) (watchdogProcess, watchdogChannel, error) {
	refuse := func() (watchdogProcess, watchdogChannel, error) {
		return nil, nil, &processdomain.NativeFailure{Reason: processdomain.RefusalHelperPreflight}
	}
	// The engine starts other processes too. One that starts between the two
	// calls would inherit the engine's end and keep a watchdog alive without it.
	syscall.ForkLock.RLock()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(pair[0])
		unix.CloseOnExec(pair[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return refuse()
	}
	parent := os.NewFile(uintptr(pair[0]), "watchdog-parent")
	child := os.NewFile(uintptr(pair[1]), "watchdog-child")
	defer child.Close()
	connection, err := net.FileConn(parent)
	parent.Close()
	if err != nil {
		return refuse()
	}
	command := exec.Command(path, WatchdogCommand)
	command.Dir = cwd
	command.Env = []string{}
	command.ExtraFiles = []*os.File{child}
	command.Stdout, command.Stderr = io.Discard, io.Discard
	command.WaitDelay = time.Second
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Image measurement and IPC setup precede the SAME final owner check.
	// No CommandContext, parent signal, inherited environment or second attempt.
	process, channel, startErr := startWatchdogHelper(ctx, check, func() (watchdogProcess, watchdogChannel, error) {
		err := command.Start()
		return &nativeWatchdogProcess{command}, connection, err
	})
	if process == nil {
		connection.Close()
	}
	return process, channel, startErr
}

// Wait gives Unknown for a watchdog that a signal was refused to: it left its
// group behind, whether or not its own report of that arrived. What it told of
// the command before stays known.
func (p *nativeWatchdogProcess) Wait() error {
	err := p.command.Wait()
	if p.command.ProcessState == nil {
		return &processdomain.NativeFailure{Unknown: true}
	}
	if err == nil {
		return nil
	}
	if p.command.ProcessState.ExitCode() == watchdogSignalRefused {
		return &processdomain.NativeFailure{Unknown: true}
	}
	// The helper normally kills its OWN group after reporting root close. Its
	// exact observed exit is known; it certifies neither command exit nor cleanup.
	if _, ok := err.(*exec.ExitError); ok {
		return nil
	}
	return &processdomain.NativeFailure{Unknown: true}
}

// GroupGone only queries the PGID established by this retained helper. A reused
// group can make the answer unverified, never authorize a new signal. Cleanup
// signals remain inside the live watchdog, which still anchors its own group.
func (p *nativeWatchdogProcess) GroupGone(deadline time.Time) bool {
	if p == nil || p.command == nil || p.command.Process == nil || p.command.ProcessState == nil ||
		p.command.Process.Pid <= 1 || p.command.ProcessState.Pid() != p.command.Process.Pid ||
		p.command.SysProcAttr == nil || !p.command.SysProcAttr.Setpgid {
		return false
	}
	return observeWatchdogGroupGone(p.command.Process.Pid, deadline, syscall.Kill, time.Now, time.Sleep)
}

func observeWatchdogGroupGone(pgid int, deadline time.Time, query func(int, syscall.Signal) error, now func() time.Time, pause func(time.Duration)) bool {
	if pgid <= 1 || query == nil || now == nil || pause == nil {
		return false
	}
	end := now().Add(250 * time.Millisecond)
	if deadline.Before(end) {
		end = deadline
	}
	for {
		err := query(-pgid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return true
		}
		if err != nil || !now().Before(end) {
			return false
		}
		remaining := end.Sub(now())
		if remaining <= 0 {
			return false
		}
		pause(min(10*time.Millisecond, remaining))
	}
}
