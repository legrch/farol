//go:build unix

package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/argument"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
)

var errDoctorFailed = failure.New(failure.Failed, "CONNECTOR_DOCTOR_FAILED")

// Doctor asks the client to check its profile. It changes nothing Farol owns.
func (s *Client) Doctor(ctx context.Context, doctor clientport.TunnelDoctor) error {
	if !admitted(ctx, doctor.Check) {
		return errWithdrawn
	}
	if !executable.Absolute(doctor.Executable.Path) {
		return errExecutableInvalid
	}
	if err := place.EnsureRoots(s.config.Root); err != nil {
		return err
	}
	if err := executable.Verify(doctor.Executable); err != nil {
		return err
	}
	if !admitted(ctx, doctor.Check) {
		return errWithdrawn
	}
	arguments := argument.DoctorArguments(place.ProfileRoot(s.config.Root))
	if _, err := s.system.run(ctx, s.command(doctor.Executable.Path, arguments, s.limits.doctor)); err != nil {
		return errDoctorFailed
	}
	return nil
}
