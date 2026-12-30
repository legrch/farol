package ledger

// Fixture is a test seam over one operation ledger: its live record data and
// its Gate, without taking the Gate. It keeps only what tests of the whole
// composition cannot reach through an operation: a record in a state no
// operation leaves it in, a record taken away, the data of a record, and the
// Gate held across their own reads.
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

// Gate is the ledger's one lock.
func (f Fixture[M, P, S]) Gate() Gate { return f.r.ledger.gate }
