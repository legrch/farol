package operation

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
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
type LedgerFixture[P Record[P]] struct{ l *Ledger[P] }

// LedgerFixtureOf returns the test seam of l.
func LedgerFixtureOf[P Record[P]](l *Ledger[P]) LedgerFixture[P] { return LedgerFixture[P]{l: l} }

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

// RecordsFixture is the same test seam over one Records: its live record
// data, its admission state and its Gate, all without taking the Gate.
type RecordsFixture[M mutating, P supervised, S targeted] struct{ r *Records[M, P, S] }

// RecordsFixtureOf returns the test seam of r.
func RecordsFixtureOf[M mutating, P supervised, S targeted](r *Records[M, P, S]) RecordsFixture[M, P, S] {
	return RecordsFixture[M, P, S]{r: r}
}

// Records is a new map over the live record data: reading and writing a
// record's fields reaches the ledger, adding to the map does not.
func (f RecordsFixture[M, P, S]) Records() map[string]*Fields[M, P, S] {
	out := make(map[string]*Fields[M, P, S], len(f.r.ledger.records))
	for id, r := range f.r.ledger.records {
		out[id] = (*Fields[M, P, S])(r)
	}
	return out
}

// Put makes fields the record of id; it stays the same record.
func (f RecordsFixture[M, P, S]) Put(id string, fields *Fields[M, P, S]) {
	f.r.ledger.records[id] = (*row[M, P, S])(fields)
}

// Delete removes the record of id.
func (f RecordsFixture[M, P, S]) Delete(id string) { delete(f.r.ledger.records, id) }

// State is the ledger's live admission state.
func (f RecordsFixture[M, P, S]) State() *ledger.State { return &f.r.ledger.state }

// Gate is the ledger's one lock.
func (f RecordsFixture[M, P, S]) Gate() Gate { return f.r.ledger.gate }

// TryLock takes the Gate when it is free and reports whether it did.
func (f RecordsFixture[M, P, S]) TryLock() bool { return LedgerFixtureOf(f.r.ledger).TryLock() }

// ScratchPending reports a self-test scratch admission in progress, without
// taking the Gate.
func (f RecordsFixture[M, P, S]) ScratchPending() bool { return f.r.ledger.scratchPending() }

// Disposition judges the ledger as RecoveryDisposition does, without taking
// the Gate.
func (f RecordsFixture[M, P, S]) Disposition(reserved bool) ledger.Disposition {
	return f.r.ledger.disposition(reserved)
}
