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

	processclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/process"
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
	go func() { processclient.Ends(group); close(ended) }()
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
		processclient.Closes(ended, l.grace)
	}
	_ = syscall.Kill(-group, syscall.SIGKILL)
	if !processclient.Closes(ended, l.grace) {
		go func() { _ = command.Wait() }()
		return nil, errRun
	}
	failed := command.Wait()
	gone := processclient.Emptied(group, l.grace)
	// What left the group may still hold the pipes; it does not hold this.
	end := time.Now().Add(l.grace)
	_, _ = output.SetReadDeadline(end), complaints.SetReadDeadline(end)
	data, rest := <-said, <-complaint
	if !well || failed != nil || !gone || data == nil || rest == nil || ctx.Err() != nil {
		return nil, errRun
	}
	return data, nil
}
