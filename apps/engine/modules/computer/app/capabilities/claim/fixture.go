package claim

import "github.com/legrch/farol/apps/engine/kernel/domain/fence"

// Fixture is a test seam that reads one claim set, without its Gate, for the
// tests of the whole composition and of the ledger over it. No operation reads
// the set: Claim consumes the ID it asks about and refuses on a revoked root
// too. Production code never constructs it.
type Fixture struct{ c *Capability }

// FixtureOf returns the test seam of c.
func FixtureOf(c *Capability) Fixture { return Fixture{c: c} }

// Len is how many IDs were ever claimed.
func (f Fixture) Len() int { return f.c.claimed.Len() }

// State is where one ID stands.
func (f Fixture) State(id string) fence.State { return f.c.claimed.State(id) }
