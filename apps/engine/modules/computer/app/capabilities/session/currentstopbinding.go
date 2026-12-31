package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// CurrentStopBinding captures the active original Go connector before C7
// durable Stop admission. It exposes no endpoint token or new host authority.
func (s *Capability[A]) CurrentStopBinding(ctx context.Context) (capability.StopConnectorBinding, error) {
	if err := s.enter(ctx); err != nil {
		return capability.StopConnectorBinding{}, err
	}
	defer s.admission.Leave()
	if s.current == nil || s.current.closing || s.current.startupUncertain ||
		s.current.opened.Endpoint.Binding.RuntimeID == "" {
		return capability.StopConnectorBinding{}, s.unavailable()
	}
	b := s.current.opened.Endpoint.Binding
	return capability.StopConnectorBinding{BuildID: b.BuildID, BackendGeneration: b.BackendGeneration,
		RuntimeID: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}, nil
}
