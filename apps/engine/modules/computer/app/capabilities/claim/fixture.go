package claim

import "github.com/legrch/farol/apps/engine/kernel/domain/fence"

// Fixture is a test seam over one claim set for the boot tests that predate
// this package and read the claim set directly. It takes no Gate, exactly
// like the field reads it replaces, and production code never constructs it.
// It is removed when those tests move next to the operations they exercise.
type Fixture struct{ c *Capability }

// FixtureOf returns the test seam of c.
func FixtureOf(c *Capability) Fixture { return Fixture{c: c} }

// Len is how many IDs were ever claimed.
func (f Fixture) Len() int { return f.c.claimed.Len() }

// State is where one ID stands.
func (f Fixture) State(id string) fence.State { return f.c.claimed.State(id) }
