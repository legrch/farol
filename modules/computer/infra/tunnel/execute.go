//go:build unix

package tunnel

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// The two one-shot commands of the client: writing its profile and checking it.
// Each runs as a direct child that is waited for; neither is the tunnel.

const maximumOutputBytes = 256 * 1024

const configureUnknown = "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN"

var (
	errResources        = failure.New(failure.Refused, "CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED")
	errConfigureFailed  = failure.New(failure.Refused, "CONNECTOR_CONFIGURE_FAILED")
	errConfigureUnknown = failure.New(failure.Unknown, configureUnknown)
	errDoctorFailed     = failure.New(failure.Failed, "CONNECTOR_DOCTOR_FAILED")
	errOutput           = errors.New("tunnel: command output exceeds its limit")
)

// Configure writes the profile with --force, once. A launch refused by the
// system changed nothing. Any other failure may follow a partial write, and no
// second configuration or start is run by this supervisor. It is refused while
// a tunnel is owned.
func (s *Supervisor) Configure(ctx context.Context, configuration client.TunnelConfiguration) error {
	held, err := s.claimConfiguration()
	if err != nil {
		return err
	}
	// The gate opens only after an unknown outcome is recorded.
	defer s.release(held)
	if s.State().Running {
		return errAlreadyRunning
	}
	if !admitted(ctx, configuration.Check) {
		return errWithdrawn
	}
	if s.config.Recheck != nil && s.config.Recheck(ctx) != nil {
		return errResources
	}
	if !admitted(ctx, configuration.Check) {
		return errWithdrawn
	}
	if !absolute(configuration.Executable.Path) {
		return errExecutableInvalid
	}
	if err := validateProfile(configuration.TunnelID, configuration.CredentialReference); err != nil {
		return err
	}
	if err := ensureRoots(s.config.Root); err != nil {
		return err
	}
	arguments, err := configureArguments(profileRoot(s.config.Root), configuration.TunnelID, configuration.CredentialReference, configuration.MCP)
	if err != nil {
		return err
	}
	if err := verifyExecutable(configuration.Executable); err != nil {
		return err
	}
	if !admitted(ctx, configuration.Check) || !admitted(ctx, configuration.Confirm) {
		return errWithdrawn
	}
	launched, err := s.system.run(ctx, s.command(configuration.Executable.Path, arguments, s.limits.configure))
	switch {
	case err == nil:
		return nil
	case !launched && (errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.EACCES)):
		return errConfigureFailed
	}
	s.mutex.Lock()
	s.unconfigured = true
	s.mutex.Unlock()
	return errConfigureUnknown
}

// Doctor asks the client to check its profile. It changes nothing Farol owns.
func (s *Supervisor) Doctor(ctx context.Context, doctor client.TunnelDoctor) error {
	if !admitted(ctx, doctor.Check) {
		return errWithdrawn
	}
	if !absolute(doctor.Executable.Path) {
		return errExecutableInvalid
	}
	if err := ensureRoots(s.config.Root); err != nil {
		return err
	}
	if err := verifyExecutable(doctor.Executable); err != nil {
		return err
	}
	if !admitted(ctx, doctor.Check) {
		return errWithdrawn
	}
	arguments := doctorArguments(profileRoot(s.config.Root))
	if _, err := s.system.run(ctx, s.command(doctor.Executable.Path, arguments, s.limits.doctor)); err != nil {
		return errDoctorFailed
	}
	return nil
}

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
	stdout := &capped{keep: run.stdout, left: maximumOutputBytes, end: cancel}
	stderr := &capped{keep: run.stderr, left: maximumOutputBytes, end: cancel}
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
