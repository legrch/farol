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
	"unsafe"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"golang.org/x/sys/unix"
)

type nativeWatchdogProcess struct {
	command *exec.Cmd
	kill    func(int, syscall.Signal) error
}

// watchdogGroupBound is how long the engine goes on ending a group whose
// watchdog is dead.
const watchdogGroupBound = time.Second

// startWatchdog starts one watchdog, the engine's image at path in its closed
// mode, as the leader of a new group and with one end of a socket pair.
func startWatchdog(ctx context.Context, path, cwd string, check func() error) (watchdogProcess, watchdogChannel, error) {
	return startWithInput(ctx, path, cwd, check, false)
}

// startWithInput gives a Full interactive launch a dedicated pipe. A blocked
// writer cannot block the watchdog control channel or the output reader.
func startWithInput(ctx context.Context, path, cwd string, check func() error, interactive bool) (watchdogProcess, watchdogChannel, error) {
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
		var write *os.File
		if interactive {
			read, pipe, err := os.Pipe()
			if err != nil {
				return refuse()
			}
			defer read.Close()
			command.Stdin, write = read, pipe
		}
		err := command.Start()
		if err != nil && command.Process == nil {
			if write != nil {
				write.Close()
			}
			return refuse()
		}
		helper := &nativeWatchdogProcess{command, syscall.Kill}
		if write != nil {
			return &interactiveProcess{helper, write}, connection, err
		}
		return helper, connection, err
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
	if p == nil || p.command == nil || p.command.Process == nil {
		return &processdomain.NativeFailure{Unknown: true}
	}
	if p.killed() {
		p.endGroup()
	}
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

// killed waits for the watchdog's end without reaping it and tells whether a
// signal ended it. The watchdog handles the signals that ask, so that signal is a
// KILL: its own one to its group or, not to be told apart, one from outside. A
// watchdog that a signal was refused to exits instead.
func (p *nativeWatchdogProcess) killed() bool {
	if p == nil || p.command == nil || p.command.Process == nil {
		return false
	}
	const byProcess, exited, killed, dumped = 1, 1, 2, 3 // P_PID and CLD_*, alike on Linux and macOS.
	for {
		var info [32]int32 // A siginfo_t: signal, errno and code come first.
		_, _, err := syscall.Syscall6(syscall.SYS_WAITID, byProcess, uintptr(p.command.Process.Pid), uintptr(unsafe.Pointer(&info)),
			syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		switch {
		case err == syscall.EINTR:
			continue
		case err != 0:
			return false
		}
		switch info[2] {
		case killed:
			return true
		case exited, dumped:
			return false
		}
		time.Sleep(10 * time.Millisecond) // macOS also answers for a stopped process.
	}
}

// endGroup ends whoever the watchdog's own KILL did not reach. macOS lists the
// members of a group first and signals them after that, so one that is being
// forked meanwhile is missed, and the watchdog died of the same KILL. Until its
// leader is reaped the group's number cannot be anybody else's.
//
// The answer of kill does not tell when the group is empty: with zombies only,
// Linux accepts the signal, and macOS refuses it with the same EPERM as for a
// member that may not be signalled. So the members are looked at. After a refusal
// nothing is signalled again. Nothing is claimed here either: GroupGone judges.
func (p *nativeWatchdogProcess) endGroup() {
	group := p.group()
	if group == 0 {
		return
	}
	refused := false
	for end, empty := time.Now().Add(watchdogGroupBound), 0; time.Now().Before(end); {
		living, err := livingMembers(group)
		if err == nil && living == 0 {
			// One look can miss a child of a member that died during that look.
			if empty++; empty == 2 {
				return
			}
			continue
		}
		empty = 0
		if !refused {
			refused = p.kill(-group, syscall.SIGKILL) != nil
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// group is the number of the group that this helper was started to lead, or 0.
func (p *nativeWatchdogProcess) group() int {
	if p == nil || p.command == nil || p.command.Process == nil || p.command.Process.Pid <= 1 ||
		p.command.SysProcAttr == nil || !p.command.SysProcAttr.Setpgid || p.command.SysProcAttr.Pgid != 0 {
		return 0
	}
	return p.command.Process.Pid
}

// GroupGone only queries the PGID established by this retained helper, after its
// leader was reaped. A reused group can make the answer unverified, never
// authorize a new signal.
func (p *nativeWatchdogProcess) GroupGone(deadline time.Time) bool {
	group := p.group()
	if group == 0 || p.command.ProcessState == nil || p.command.ProcessState.Pid() != group {
		return false
	}
	return observeWatchdogGroupGone(group, deadline, syscall.Kill, time.Now, time.Sleep)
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

type interactiveProcess struct {
	*nativeWatchdogProcess
	input *os.File
}

func (p *interactiveProcess) Wait() error {
	defer p.input.Close()
	return p.nativeWatchdogProcess.Wait()
}

// Input has a single caller at a time. Never retry a short or failed write.
func (c *Child) Input(ctx context.Context, text string, eof bool) error {
	c.mutex.Lock()
	helper, ok := c.process.(*watchdogChild)
	ready := ok && c.full && !c.finished && !c.signalAttempted && c.root == processdomain.RootRunning
	c.mutex.Unlock()
	if !ready || ctx.Err() != nil {
		return io.ErrClosedPipe
	}
	p, ok := helper.process.(*interactiveProcess)
	if !ok {
		return io.ErrClosedPipe
	}
	if text != "" {
		deadline := time.Now().Add(2 * time.Second)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		if helper.deadline.Before(deadline) {
			deadline = helper.deadline
		}
		if err := p.input.SetWriteDeadline(deadline); err != nil {
			return err
		}
		stop := context.AfterFunc(ctx, func() { p.input.Close() })
		n, err := p.input.WriteString(text)
		if !stop() || err != nil || n != len(text) {
			return io.ErrShortWrite
		}
	}
	if eof {
		return p.input.Close()
	}
	return ctx.Err()
}
