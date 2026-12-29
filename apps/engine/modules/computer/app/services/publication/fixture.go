package publication

import "context"

// Fixture is a test seam over one Service for the boot tests that predate
// this package and read or set the root state directly. It takes no gate,
// exactly like the field reads and writes it replaces, and production code
// never constructs it. It is removed when those tests move next to the
// operations they exercise.
type Fixture struct{ s *Service }

// FixtureOf returns the test seam of s.
func FixtureOf(s *Service) Fixture { return Fixture{s: s} }

// GuardGate is the gate of one slot's guard.
func (f Fixture) GuardGate(g *Guard) Gate { return g.gate }

// Revision is the fence revision.
func (f Fixture) Revision() uint64 { return f.s.activation.Revision }

// SetRevision sets the fence revision.
func (f Fixture) SetRevision(revision uint64) { f.s.activation.Revision = revision }

// Active reports the fence's active bit.
func (f Fixture) Active() bool { return f.s.activation.Active }

// SetActive sets the fence's active bit.
func (f Fixture) SetActive(active bool) { f.s.activation.Active = active }

// Exhausted reports whether the fence is exhausted.
func (f Fixture) Exhausted() bool { return f.s.activation.Exhausted }

// SetExhausted sets whether the fence is exhausted.
func (f Fixture) SetExhausted(exhausted bool) { f.s.activation.Exhausted = exhausted }

// Unknown reports the root's uncertainty.
func (f Fixture) Unknown() bool { return f.s.unknown }

// SetUnknown sets the root's uncertainty.
func (f Fixture) SetUnknown(unknown bool) { f.s.unknown = unknown }

// Retiring reports the root's retirement.
func (f Fixture) Retiring() bool { return f.s.retiring }

// Withdraw withdraws the fence, taking the fence gate, as Withdraw does.
func (f Fixture) Withdraw() (uint64, error) { return f.s.withdraw() }

// Activate activates the fence, as the commit of an admission does.
func (f Fixture) Activate(fence uint64) error {
	_, err := f.s.Commit(context.Background(), CommitCommand{Fence: fence, Activate: true})
	return err
}

// Inactive reports, as Inactive does, whether fence may start an effect.
func (f Fixture) Inactive(fence uint64) bool {
	out, _ := f.s.Inactive(context.Background(), InactiveQuery{Fence: fence})
	return out.Inactive
}

// Revoked reports the root's revocation as the claim set reads it.
func (f Fixture) Revoked() bool { return f.s.revoked() }

// Known is the live record, nil without one. Tests may read and set its
// fields as they set the record's fields before it moved.
func (f Fixture) Known() *Known { return f.s.known }

// SetKnown replaces the live record.
func (f Fixture) SetKnown(known *Known) { f.s.known = known }

// Renewal is the attached renewal.
func (f Fixture) Renewal() *Renewal { return f.s.renewal }

// WithRenewalCurrent runs inspect while renewal, or the owner's own
// publication for nil, is current, as Refresh checks it.
func (f Fixture) WithRenewalCurrent(ctx context.Context, renewal *Renewal, inspect func() error) error {
	return f.s.withRenewalCurrent(ctx, renewal, inspect)
}
