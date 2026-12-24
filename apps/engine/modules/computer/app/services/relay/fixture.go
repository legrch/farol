package relay

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// Fixture is a test seam over one Service for the composition tests that drive
// its joins without the call table and read its entries. It takes no gate of its
// own and production code never constructs it.
type Fixture struct{ s *Service }

// FixtureOf returns the test seam of s.
func FixtureOf(s *Service) Fixture { return Fixture{s: s} }

// Bind attaches a turn and returns its route.
func (f Fixture) Bind(ctx context.Context, operation string, binding peer.IntentBinding, current peer.RelayAdmission, workspaces []string, write bool) (capability.RelayRoute, error) {
	return f.s.bind(ctx, operation, binding, current, workspaces, write)
}

// Consult joins one read call on route, nil to attach.
func (f Fixture) Consult(ctx context.Context, selected peer.RelayTurn, correlation peer.RelayCorrelation, request capability.RelayInvocation, relativePath string, route capability.RelayRoute) (*capability.RelayContent, peer.RelayCall, capability.RelayRoute, error) {
	return f.s.consult(ctx, selected, correlation, request, relativePath, route)
}

// Perform joins one mutation call on route, nil to attach. It reports whether
// the Chat request was recorded.
func (f Fixture) Perform(ctx context.Context, selected peer.RelayTurn, correlation peer.RelayCorrelation, request capability.RelayInvocation, mutation capability.RelayMutation, route capability.RelayRoute) (Attempt, bool, error) {
	joined, err := f.s.perform(ctx, selected, correlation, request, mutation, route)
	if joined == nil {
		return Attempt{}, false, err
	}
	return Attempt{Operation: joined.operation, Call: joined.call, Route: joined.route, Outcome: joined.outcome}, true, err
}

// Attempt is the test view of one mutation join.
type Attempt struct {
	Operation capability.RelayOperation
	Call      peer.RelayCall
	Route     capability.RelayRoute
	Outcome   capability.RelayOutcome
}

// Settle records a settled call that keeps only its key.
func (f Fixture) Settle(handle, call string) { f.s.calls[key{handle, call}] = &record{settled: true} }

// Entry is the test view of one call, false when the table has none.
func (f Fixture) Entry(handle, call string) (Entry, bool) {
	entry, ok := f.s.calls[key{handle, call}]
	if !ok {
		return Entry{}, false
	}
	return Entry{Receipt: entry.receipt, Correlation: entry.correlation, Call: entry.call, Attempted: entry.attempted, Settled: entry.settled}, true
}

// Entry is one call of the table.
type Entry struct {
	Receipt            capability.RelayReceipt
	Correlation        peer.RelayCorrelation
	Call               peer.RelayCall
	Attempted, Settled bool
}

// Turns counts the conversation handles with a chain.
func (f Fixture) Turns() int { return len(f.s.turns) }
