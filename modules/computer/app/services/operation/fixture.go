package operation

import (
	"github.com/legrch/farol/modules/computer/domain/ledger"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
)

// Fixture is a test seam over one claim set for the boot tests that predate
// this package and read the claim set directly. It takes no Gate, exactly
// like the field reads it replaces, and production code never constructs it.
// It is removed when those tests move next to the operations they exercise.
type Fixture struct{ s *Service }

// FixtureOf returns the test seam of s.
func FixtureOf(s *Service) Fixture { return Fixture{s: s} }

// Len is how many IDs were ever claimed.
func (f Fixture) Len() int { return f.s.claimed.Len() }

// State is where one ID stands.
func (f Fixture) State(id string) fence.State { return f.s.claimed.State(id) }

// LedgerFixture is the same test seam over one Ledger: its live records,
// its admission state and its Gate, all without taking the Gate.
type LedgerFixture[P Record] struct{ l *Ledger[P] }

// LedgerFixtureOf returns the test seam of l.
func LedgerFixtureOf[P Record](l *Ledger[P]) LedgerFixture[P] { return LedgerFixture[P]{l: l} }

// Records is the ledger's live record map.
func (f LedgerFixture[P]) Records() map[string]P { return f.l.records }

// State is the ledger's live admission state.
func (f LedgerFixture[P]) State() *ledger.State { return &f.l.state }

// Gate is the ledger's one lock.
func (f LedgerFixture[P]) Gate() Gate { return f.l.gate }

// TryLock takes the Gate when it is free and reports whether it did. The Gate
// must have a TryLock of its own.
func (f LedgerFixture[P]) TryLock() bool {
	return f.l.gate.(interface{ TryLock() bool }).TryLock()
}

// Disposition judges the ledger as RecoveryDisposition does, without taking
// the Gate.
func (f LedgerFixture[P]) Disposition(reserved bool) ledger.Disposition {
	return f.l.disposition(reserved)
}

// ScratchPending reports a self-test scratch admission in progress, without
// taking the Gate.
func (f LedgerFixture[P]) ScratchPending() bool { return f.l.scratchPending() }
