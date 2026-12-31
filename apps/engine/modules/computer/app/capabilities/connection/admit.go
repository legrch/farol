package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Admit judges a health check of the owner before anything is sampled.
func (s *Capability) Admit(ctx context.Context, runtime string) (*capability.TunnelAdmission, error) {
	held, readable := s.saved(ctx)
	if !readable {
		return &capability.TunnelAdmission{Refused: codeUnavailable}, nil
	}
	return &capability.TunnelAdmission{Refused: refusalOf(connector.AdmitHealth(held, s.deps.BuildID, runtime))}, nil
}
