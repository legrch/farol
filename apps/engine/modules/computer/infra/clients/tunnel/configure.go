//go:build unix

package tunnel

import (
	"context"
	"errors"
	"syscall"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Configure writes the profile with --force, once. A launch refused by the
// system changed nothing. Any other failure may follow a partial write, and no
// second configuration or start is run by this supervisor. It is refused while
// a tunnel is owned.
func (s *Client) Configure(ctx context.Context, configuration clientport.TunnelConfiguration) error {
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
