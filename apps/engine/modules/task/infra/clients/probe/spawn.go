//go:build darwin || linux

package probe

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"
)

// limits bound one run.
type limits struct {
	time   time.Duration
	output int64
	// grace is how long what was asked to end has before it is killed, and how
	// long the end of what was killed is waited for.
	grace time.Duration
}

var errRun = errors.New("codex probe did not end well")

// run executes one program without a shell and answers its standard output. It
// runs in a process group of its own, because the npm entry of Codex is a wrapper
// around the native program. Whatever way it ends, that whole group has ended
// when run returns without an error; where that was not seen, there is an error.
func run(ctx context.Context, directory string, environment []string, l limits, name string, arguments ...string) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	output, written, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer output.Close()
	complaints, complained, err := os.Pipe()
	if err != nil {
		_ = written.Close()
		return nil, err
	}
	defer complaints.Close()
	command := exec.Command(name, arguments...)
	command.Dir, command.Env, command.Stdout, command.Stderr = directory, environment, written, complained
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = command.Start()
	_, _ = written.Close(), complained.Close()
	if err != nil {
		return nil, err
	}
	over := make(chan struct{}, 2)
	collect := func(from io.Reader) <-chan []byte {
		read := make(chan []byte, 1)
		go func() {
			data, err := io.ReadAll(io.LimitReader(from, l.output+1))
			if int64(len(data)) > l.output {
				over <- struct{}{}
				data = nil
			} else if err != nil {
				data = nil
			} else if data == nil {
				data = []byte{}
			}
			read <- data
		}()
		return read
	}
	said, complaint := collect(output), collect(complaints)

	group := command.Process.Pid
	ended := make(chan struct{})
	go func() { ends(group); close(ended) }()
	bound := time.NewTimer(l.time)
	defer bound.Stop()
	well := false
	select {
	case <-ended:
		well = true
	case <-ctx.Done():
	case <-over:
	case <-bound.C:
	}
	// The leader is not reaped until its group was signalled, so that the number
	// is nobody else's.
	if !well {
		_ = syscall.Kill(-group, syscall.SIGTERM)
		closes(ended, l.grace)
	}
	_ = syscall.Kill(-group, syscall.SIGKILL)
	if !closes(ended, l.grace) {
		go func() { _ = command.Wait() }()
		return nil, errRun
	}
	failed := command.Wait()
	gone := emptied(group, l.grace)
	// What left the group may still hold the pipes; it does not hold this.
	end := time.Now().Add(l.grace)
	_, _ = output.SetReadDeadline(end), complaints.SetReadDeadline(end)
	data, rest := <-said, <-complaint
	if !well || failed != nil || !gone || data == nil || rest == nil || ctx.Err() != nil {
		return nil, errRun
	}
	return data, nil
}

func closes(ended <-chan struct{}, bound time.Duration) bool {
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case <-ended:
		return true
	case <-timer.C:
		return false
	}
}

// ends waits until the process has ended without reaping it.
func ends(process int) {
	const byProcess, stopped = 1, 5 // P_PID and CLD_STOPPED, alike on Linux and macOS.
	for {
		var info [32]int32 // A siginfo_t: signal, errno and code come first.
		_, _, err := syscall.Syscall6(syscall.SYS_WAITID, byProcess, uintptr(process), uintptr(unsafe.Pointer(&info)),
			syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if err == syscall.EINTR || err == 0 && info[2] >= stopped {
			time.Sleep(10 * time.Millisecond) // macOS also answers for a stopped process.
			continue
		}
		return
	}
}

// emptied waits until the group has no member. Its members were killed and are
// reaped by whoever adopts them, so only their end is waited for.
func emptied(group int, bound time.Duration) bool {
	for end := time.Now().Add(bound); ; time.Sleep(5 * time.Millisecond) {
		if errors.Is(syscall.Kill(-group, 0), syscall.ESRCH) {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}
