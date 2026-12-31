package publication

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// Fixture is a test seam over one Capability for the boot tests that predate
// this package and read or set the root state directly. It takes no gate,
// exactly like the field reads and writes it replaces, and production code
// never constructs it. It is removed when those tests move next to the
// operations they exercise.
type Fixture struct{ s *Capability }

// FixtureOf returns the test seam of s.
func FixtureOf(s *Capability) Fixture { return Fixture{s: s} }

// GuardGate is the gate of one slot's guard.
func (f Fixture) GuardGate(g *Guard) Gate { return g.gate }

// Fence is the fence as it stands.
func (f Fixture) Fence() rules.Fence { return f.s.activation }

// SetRevision sets the fence revision.
func (f Fixture) SetRevision(revision uint64) { f.s.activation.Revision = revision }

// SetActive sets the fence's active bit.
func (f Fixture) SetActive(active bool) { f.s.activation.Active = active }

// SetExhausted sets whether the fence is exhausted.
func (f Fixture) SetExhausted(exhausted bool) { f.s.activation.Exhausted = exhausted }

// SetUnknown sets the root's uncertainty.
func (f Fixture) SetUnknown(unknown bool) { f.s.unknown = unknown }

// Known is the live record, nil without one. Tests may read and set its
// fields as they set the record's fields before it moved.
func (f Fixture) Known() *rules.Known { return f.s.known }

// SetKnown replaces the live record.
func (f Fixture) SetKnown(known *rules.Known) { f.s.known = known }

// Renewal is the attached renewal.
func (f Fixture) Renewal() *Renewal { return f.s.renewal }

// WithRenewalCurrent runs inspect while renewal, or the owner's own
// publication for nil, is current, as Refresh checks it.
func (f Fixture) WithRenewalCurrent(ctx context.Context, renewal *Renewal, inspect func() error) error {
	return f.s.withRenewalCurrent(ctx, renewal, inspect)
}
