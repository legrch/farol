package intent

import "github.com/legrch/farol/modules/computer/app/port"

// Fixture is a test seam over one Service for the composition tests that read
// its previews. It takes no gate beyond the lookup's own and production code
// never constructs it.
type Fixture struct{ s *Service }

// FixtureOf returns the test seam of s.
func FixtureOf(s *Service) Fixture { return Fixture{s: s} }

// Chat is the Chat owner that admits, nil without one.
func (f Fixture) Chat() port.IntentChat { return f.s.chat }

// Shared reports the installed shared Chat owner.
func (f Fixture) Shared() bool { return f.s.shared != nil }

// Consumed is the consumed Task and Turn IDs.
func (f Fixture) Consumed() (tasks, turns map[string]bool) { return f.s.tasks, f.s.turns }

// SetApprovals replaces the clock of later account approvals.
func (f Fixture) SetApprovals(clock port.IntentClock) { f.s.approvals = clock }

// Lookup is the preview captured under an admission operation, committed or not.
func (f Fixture) Lookup(operation string) (Preview, bool) {
	c, ok := f.s.captured[operation]
	return Preview{c: c}, ok
}

// Captured selects a preview by its receipt, as every operation does.
func (f Fixture) Captured(receipt port.IntentReceipt) (Preview, error) {
	c, err := f.s.lookup(receipt)
	return Preview{c: c}, err
}

// Preview is the test view of one captured preview.
type Preview struct{ c *preview }

// Owner is the captured Chat owner.
func (p Preview) Owner() port.IntentOwner { return p.c.owner }

// Binding is the preview's Chat identity.
func (p Preview) Binding() port.IntentBinding { return p.c.binding }

// Admitted reports a committed receipt.
func (p Preview) Admitted() bool { return p.c.admission != nil }

// Routed reports the committed route.
func (p Preview) Routed() bool { return p.c.issuer != nil }

// Activated reports the committed activation.
func (p Preview) Activated() bool { return p.c.activation != nil }

// Account is the captured approval owner, nil before an approval.
func (p Preview) Account() port.IntentAccount { return p.c.account }

// SetAccount replaces the captured approval owner.
func (p Preview) SetAccount(account port.IntentAccount) { p.c.account = account }

// Approved is the published approval receipt, nil without one.
func (p Preview) Approved() *Approved { return p.c.accountReceipt }

// Revoked reports a known revocation.
func (p Preview) Revoked() bool { return p.c.accountRevoked }

// Promoted is the retained turn, nil before a promotion.
func (p Preview) Promoted() *port.IntentHandle { return p.c.promoted }

// Capture is the resolved selection, nil without one.
func (p Preview) Capture() *port.IntentCapture { return p.c.modelCapture }
