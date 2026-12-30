package ledger

import "github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"

// Fixture is a test seam over one operation ledger: its live record
// data, its admission state and its Gate, all without taking the Gate.
type Fixture[M mutating, P supervised, S targeted] struct{ r *Capability[M, P, S] }

// FixtureOf returns the test seam of r.
func FixtureOf[M mutating, P supervised, S targeted](r *Capability[M, P, S]) Fixture[M, P, S] {
	return Fixture[M, P, S]{r: r}
}

// Records is a new map over the live record data: reading and writing a
// record's fields reaches the ledger, adding to the map does not.
func (f Fixture[M, P, S]) Records() map[string]*Fields[M, P, S] {
	out := make(map[string]*Fields[M, P, S], len(f.r.ledger.records))
	for id, r := range f.r.ledger.records {
		out[id] = (*Fields[M, P, S])(r)
	}
	return out
}

// Put makes fields the record of id; it stays the same record.
func (f Fixture[M, P, S]) Put(id string, fields *Fields[M, P, S]) {
	f.r.ledger.records[id] = (*row[M, P, S])(fields)
}

// Delete removes the record of id.
func (f Fixture[M, P, S]) Delete(id string) { delete(f.r.ledger.records, id) }

// State is the ledger's live admission state.
func (f Fixture[M, P, S]) State() *ledger.State { return &f.r.ledger.state }

// Gate is the ledger's one lock.
func (f Fixture[M, P, S]) Gate() Gate { return f.r.ledger.gate }

// TryLock takes the Gate when it is free and reports whether it did.
func (f Fixture[M, P, S]) TryLock() bool {
	return f.r.ledger.gate.(interface{ TryLock() bool }).TryLock()
}

// ScratchPending reports a self-test scratch admission in progress, without
// taking the Gate.
func (f Fixture[M, P, S]) ScratchPending() bool { return f.r.ledger.scratchPending() }

// Disposition judges the ledger as RecoveryDisposition does, without taking
// the Gate.
func (f Fixture[M, P, S]) Disposition(reserved bool) ledger.Disposition {
	return f.r.ledger.disposition(reserved)
}
