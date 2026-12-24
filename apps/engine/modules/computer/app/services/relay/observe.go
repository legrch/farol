package relay

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// ObserveQuery selects the retained attempt of one mutation call.
type ObserveQuery struct{ Handle, CallID string }

// ObserveResult is the retained attempt and what it reports now.
type ObserveResult struct {
	Operation capability.RelayOperation
	Outcome   capability.RelayOutcome
}

// Observe reads the original attempt of a call of this handle's turn. It starts
// nothing and settles nothing.
func (s *Service) Observe(ctx context.Context, q ObserveQuery) (*ObserveResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.deps.Invalid()
	}
	selected, err := s.deps.Chat.Select(q.Handle)
	if err != nil {
		return nil, err
	}
	operation := s.retained(key{q.Handle, q.CallID}, selected.Binding())
	if operation == nil {
		return nil, s.deps.Unavailable()
	}
	outcome, err := operation.Read(ctx)
	if err != nil {
		return nil, err
	}
	return &ObserveResult{Operation: operation, Outcome: outcome}, nil
}

// retained is the attempt of a call whose turn had this binding.
func (s *Service) retained(id key, binding peer.IntentBinding) capability.RelayOperation {
	s.deps.Table.Lock()
	defer s.deps.Table.Unlock()
	entry := s.calls[id]
	if entry == nil || entry.correlation == nil || entry.correlation.Binding() != binding {
		return nil
	}
	return entry.operation
}
