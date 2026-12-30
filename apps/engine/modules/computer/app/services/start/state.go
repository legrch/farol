package start

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// StateQuery asks what this process holds of the connector.
type StateQuery struct{}

// StateResult is its answer, from memory.
type StateResult struct {
	Running bool
	// Ended: the end of the client was seen, while its group is still owned.
	Ended bool
	// Unresolved: an effect of the connector has no confirmed end, the tunnel's
	// own or a runtime which nothing could record.
	Unresolved bool
	// Unrecorded: it is a runtime which nothing could record. No Stop settles it.
	Unrecorded bool
	// Starting: a start, a recovery or the record of an unknown transport is
	// under way.
	Starting bool
	// Recovering: that is a recovery, and no Stop has been taken over it.
	Recovering bool
	// RuntimeGeneration names the tunnel this process owns, empty where none.
	RuntimeGeneration string
	// Session is the session that belongs to exactly what the rest says.
	Session connector.Session
	// KeepsStopping: Farol no longer starts the lost connector again by itself.
	KeepsStopping bool
	// Restarts are the starts of a lost connector that count against its limit.
	Restarts connector.Restarts
}

// State waits for nothing that is under way. A session is opened before its
// tunnel runs and closed after it, and none comes back: one that stayed the same
// around the look at the tunnel is that tunnel's.
func (s *Service) State(context.Context, StateQuery) (*StateResult, error) {
	for session := s.deps.Session.Last(); ; {
		tunnel := s.deps.Tunnel.State()
		seen := &StateResult{
			Running: tunnel.Running, Ended: tunnel.Exit != nil, Unresolved: s.unresolved(), Unrecorded: s.unrecorded(), Starting: s.starting(), Recovering: s.recovering(),
			RuntimeGeneration: tunnel.RuntimeGeneration, Session: session, KeepsStopping: s.keepsStopping(),
			Restarts: s.restarts(),
		}
		after := s.deps.Session.Last()
		if after == session {
			return seen, nil
		}
		session = after
	}
}
