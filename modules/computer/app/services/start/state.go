package start

import "context"

// StateQuery asks what this process holds of the connector.
type StateQuery struct{}

// StateResult is its answer, from memory.
type StateResult struct {
	Running bool
	// Unresolved: an effect of the connector has no confirmed end, the tunnel's
	// own or a runtime which nothing could record.
	Unresolved bool
	// Starting: a start, a recovery or the record of an unknown transport is
	// under way.
	Starting bool
	// RuntimeGeneration names the tunnel this process owns, empty where none.
	RuntimeGeneration string
}

// State waits for nothing that is under way.
func (s *Service) State(context.Context, StateQuery) (*StateResult, error) {
	tunnel := s.deps.Tunnel.State()
	return &StateResult{
		Running: tunnel.Running, Unresolved: s.unresolved(), Starting: s.starting(),
		RuntimeGeneration: tunnel.RuntimeGeneration,
	}, nil
}
