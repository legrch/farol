package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// CurrentStopBindingQuery asks for the active original connector.
type CurrentStopBindingQuery struct{}

// CurrentStopBindingResult is the binding of the active original connector.
type CurrentStopBindingResult struct {
	Binding wire.Binding
}

// CurrentStopBinding captures the active original connector before C7
// durable Stop admission. It exposes no endpoint token or new host authority.
func (s *Service[A]) CurrentStopBinding(ctx context.Context, _ CurrentStopBindingQuery) (*CurrentStopBindingResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if s.current == nil || s.current.closing || s.current.startupUncertain ||
		s.current.opened.Endpoint.Binding.RuntimeID == "" {
		return nil, s.unavailable()
	}
	return &CurrentStopBindingResult{Binding: s.current.opened.Endpoint.Binding}, nil
}
