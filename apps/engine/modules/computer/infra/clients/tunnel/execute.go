//go:build unix

package tunnel

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// The two one-shot commands of the client: writing its profile and checking it.
// Each runs as a direct child that is waited for; neither is the tunnel.

const maximumOutputBytes = 256 * 1024

const configureUnknown = "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN"

var (
	errConfigureFailed  = failure.New(failure.Refused, "CONNECTOR_CONFIGURE_FAILED")
	errConfigureUnknown = failure.New(failure.Unknown, configureUnknown)
	errDoctorFailed     = failure.New(failure.Failed, "CONNECTOR_DOCTOR_FAILED")
	errOutput           = errors.New("tunnel: command output exceeds its limit")
)

// capped ends the command once a stream says too much. It keeps the stream
// only where one is given.
type capped struct {
	keep     *bytes.Buffer
	left     int
	end      context.CancelFunc
	exceeded bool
}

func (c *capped) Write(p []byte) (int, error) {
	if len(p) > c.left {
		c.exceeded = true
		c.end()
		return 0, errOutput
	}
	c.left -= len(p)
	if c.keep != nil {
		c.keep.Write(p)
	}
	return len(p), nil
}

// runCommand runs one command to its end. launched says whether a process
// existed. On timeout or too much output it is sent TERM, and KILL a second
// later.
func runCommand(ctx context.Context, run command) (launched bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, run.timeout)
	defer cancel()
	execution := exec.CommandContext(ctx, run.path, run.arguments...)
	execution.Dir, execution.Env = run.directory, run.environment
	execution.Cancel = func() error { return execution.Process.Signal(syscall.SIGTERM) }
	execution.WaitDelay = time.Second
	stdout := &capped{
		keep: run.stdout,
		left: maximumOutputBytes,
		end:  cancel,
	}
	stderr := &capped{
		keep: run.stderr,
		left: maximumOutputBytes,
		end:  cancel,
	}
	execution.Stdout, execution.Stderr = stdout, stderr
	if err := execution.Start(); err != nil {
		return false, err
	}
	err = execution.Wait()
	switch {
	case stdout.exceeded || stderr.exceeded:
		return true, errOutput
	// A successful command whose descendants still hold a stream succeeded.
	case errors.Is(err, exec.ErrWaitDelay) && execution.ProcessState.Success():
		return true, nil
	}
	return true, err
}
