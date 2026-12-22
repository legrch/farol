package relay

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
)

// Fixture is a test seam over one Service for the composition tests that drive
// its joins without the call table and read its entries. It takes no gate of its
// own and production code never constructs it.
type Fixture struct{ s *Service }

// FixtureOf returns the test seam of s.
func FixtureOf(s *Service) Fixture { return Fixture{s: s} }

// Bind attaches a turn and returns its route.
func (f Fixture) Bind(ctx context.Context, operation string, binding port.IntentBinding, current port.RelayAdmission, workspaces []string, write bool) (port.RelayRoute, error) {
	return f.s.bind(ctx, operation, binding, current, workspaces, write)
}

// Consult joins one read call on route, nil to attach.
func (f Fixture) Consult(ctx context.Context, selected port.RelayTurn, correlation port.RelayCorrelation, request port.RelayInvocation, relativePath string, route port.RelayRoute) (*port.RelayContent, port.RelayCall, port.RelayRoute, error) {
	return f.s.consult(ctx, selected, correlation, request, relativePath, route)
}

// Perform joins one mutation call on route, nil to attach. It reports whether
// the Chat request was recorded.
func (f Fixture) Perform(ctx context.Context, selected port.RelayTurn, correlation port.RelayCorrelation, request port.RelayInvocation, mutation port.RelayMutation, route port.RelayRoute) (Attempt, bool, error) {
	joined, err := f.s.perform(ctx, selected, correlation, request, mutation, route)
	if joined == nil {
		return Attempt{}, false, err
	}
	return Attempt{Operation: joined.operation, Call: joined.call, Route: joined.route, Outcome: joined.outcome}, true, err
}

// Attempt is the test view of one mutation join.
type Attempt struct {
	Operation port.RelayOperation
	Call      port.RelayCall
	Route     port.RelayRoute
	Outcome   port.RelayOutcome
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
	Receipt            port.RelayReceipt
	Correlation        port.RelayCorrelation
	Call               port.RelayCall
	Attempted, Settled bool
}

// Turns counts the conversation handles with a chain.
func (f Fixture) Turns() int { return len(f.s.turns) }
