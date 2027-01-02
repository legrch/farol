package session

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// CurrentStopBinding captures the active original Go connector before C7
// durable Stop admission. It exposes no endpoint token or new host authority.
func (s *Capability[A]) CurrentStopBinding(ctx context.Context) (capabilityport.StopConnectorBinding, error) {
	if err := s.enter(ctx); err != nil {
		return capabilityport.StopConnectorBinding{}, err
	}
	defer s.admission.Leave()
	if s.current == nil || s.current.closing || s.current.startupUncertain ||
		s.current.opened.Endpoint.Binding.RuntimeID == "" {
		return capabilityport.StopConnectorBinding{}, workspace.Unavailable()
	}
	b := s.current.opened.Endpoint.Binding
	return capabilityport.StopConnectorBinding{
		BuildID:             b.BuildID,
		BackendGeneration:   b.BackendGeneration,
		RuntimeID:           b.RuntimeID,
		ConnectorGeneration: b.ConnectorGeneration,
	}, nil
}
