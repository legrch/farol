//go:build unix

package tunnel

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Doctor asks the client to check its profile. It changes nothing Farol owns.
func (s *Client) Doctor(ctx context.Context, doctor clientport.TunnelDoctor) error {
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
