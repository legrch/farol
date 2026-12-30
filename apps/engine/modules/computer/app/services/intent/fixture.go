package intent

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"

// Fixture is a test seam over one Service for the composition tests that approve
// an account against their own clock: no public operation replaces the clock a
// composed root was built with. Production code never constructs it.
type Fixture struct{ s *Service }

// FixtureOf returns the test seam of s.
func FixtureOf(s *Service) Fixture { return Fixture{s: s} }

// SetApprovals replaces the clock of later account approvals.
func (f Fixture) SetApprovals(clock peer.IntentClock) { f.s.approvals = clock }
