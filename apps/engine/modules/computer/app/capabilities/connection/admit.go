package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Admit judges a health check of the owner before anything is sampled.
func (s *Capability) Admit(ctx context.Context, runtime string) (*capabilityport.TunnelAdmission, error) {
	held, readable := s.saved(ctx)
	if !readable {
		return &capabilityport.TunnelAdmission{Refused: codeUnavailable}, nil
	}
	return &capabilityport.TunnelAdmission{Refused: refusalOf(connector.AdmitHealth(held, s.deps.BuildID, runtime))}, nil
}
