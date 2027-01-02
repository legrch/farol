//go:build darwin || linux

package daemon

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	processclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/process"
	"github.com/legrch/farol/pkg/websocket"
)

// The process of one connection: its proxy, its pipes and their end.

type pipes struct {
	in  *os.File
	out *os.File
}

func (p *pipes) Read(b []byte) (int, error) {
	return p.out.Read(b)
}

func (p *pipes) Write(b []byte) (int, error) {
	return p.in.Write(b)
}

func (p *pipes) Close() error {
	return errors.Join(p.in.Close(), p.out.Close())
}

// start runs the proxy in a process group of its own, because the npm entry of
// Codex is a wrapper around the native program.
func (c *connection) start() error {
	input, write, err := os.Pipe()
	if err != nil {
		return err
	}
	defer input.Close()
	read, output, err := os.Pipe()
	if err != nil {
		_ = write.Close()
		return err
	}
	defer output.Close()
	c.command = exec.Command(c.host.Executable, "app-server", "proxy", "--sock", c.socket.Path)
	c.command.Dir = c.folder
	c.command.Env = []string{"HOME=" + c.folder, "PATH=" + boundaryclient.ChildPath, "NO_COLOR=1", "TERM=dumb"}
	// What it complains of goes nowhere: it may name the owner's work.
	c.command.Stdin, c.command.Stdout = input, output
	c.command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.stream = &pipes{
		in:  write,
		out: read,
	}
	if err := c.command.Start(); err != nil {
		_ = c.stream.Close()
		return err
	}
	c.ws = websocket.New(c.stream, domain.ErrProxyProtocol)
	go func() {
		processclient.Ends(c.command.Process.Pid)
		close(c.ended)
	}()
	return nil
}

// Close ends the group of the proxy that this connection started, and nothing
// else. It answers an error unless the launcher's end and an empty group were
// seen.
func (c *connection) Close() error {
	c.closing.Do(func() {
		_ = c.stream.Close()
		if !c.ends() {
			c.closeErr = domain.ErrUnknown
		}
		_ = os.RemoveAll(c.folder)
	})
	return c.closeErr
}

func (c *connection) ends() bool {
	group, bounds := c.command.Process.Pid, c.owner.bounds
	// A proxy whose pipes are closed leaves by itself. What it started may not,
	// so the group is signalled either way.
	processclient.Closes(c.ended, bounds.exited)
	_ = syscall.Kill(-group, syscall.SIGTERM)
	processclient.Closes(c.ended, bounds.ended)
	_ = syscall.Kill(-group, syscall.SIGKILL)
	// The leader is not reaped until its group was signalled, so that the number
	// is nobody else's.
	if !processclient.Closes(c.ended, bounds.killed) {
		go func() { _ = c.command.Wait() }()
		return false
	}
	_ = c.command.Wait()
	return c.command.ProcessState != nil && processclient.Emptied(group, bounds.killed)
}
