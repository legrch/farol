package publication

// Fixture is a test seam over one Capability for what no public operation
// gives: the gate of a slot's guard, which composition makes and a test holds
// to keep a connector call waiting while it cancels the call and withdraws the
// root; and a fence near its last revision, which refuses the withdrawal of a
// closing run.
type Fixture struct{ s *Capability }

// FixtureOf returns the test seam of s.
func FixtureOf(s *Capability) Fixture {
	return Fixture{s: s}
}

// GuardGate is the gate of one slot's guard.
func (f Fixture) GuardGate(g *Guard) Gate {
	return g.gate
}

// SetRevision sets the fence revision.
func (f Fixture) SetRevision(revision uint64) {
	f.s.activation.Revision = revision
}
