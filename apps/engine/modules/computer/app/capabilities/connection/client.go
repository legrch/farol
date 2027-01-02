package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Client judges the choice of a tunnel client. Probed says that its file was
// asked already: only then does a running client refuse it. Settings that cannot
// be read refuse it.
func (s *Capability) Client(ctx context.Context, probed bool) (*capabilityport.TunnelAdmission, error) {
	held, readable := s.saved(ctx)
	if !readable {
		return &capabilityport.TunnelAdmission{Refused: codeUnavailable}, nil
	}
	return &capabilityport.TunnelAdmission{Refused: refusalOf(connector.AdmitClient(held, probed && s.deps.Starts.State().Running))}, nil
}
