package operation

import "github.com/legrch/farol/modules/computer/domain/ledger"

// Scope is one held ledger Gate for the code that has not moved into this
// package yet: the connector mutation path, which leaves boot in P8, and the
// self-test paths, which leave in P9. The connector process operations reach
// the ledger through a View instead. Its methods read and change
// ledger state; they exist only on a Scope obtained from Enter, so holding
// one proves the caller holds the Gate. The Gate is the ledger's one lock,
// the same one every Ledger operation takes. A Scope used after Leave panics.
//
// Scope is temporary: it is removed when those paths become operations of
// their own services.
type Scope[P Record] struct {
	l    *Ledger[P]
	left bool
}

// Enter takes the ledger Gate and returns its Scope.
func (l *Ledger[P]) Enter() *Scope[P] {
	l.gate.Lock()
	return &Scope[P]{l: l}
}

// Leave releases the Gate. A second Leave panics.
func (c *Scope[P]) Leave() {
	c.held()
	c.left = true
	c.l.gate.Unlock()
}

func (c *Scope[P]) held() *Ledger[P] {
	if c.left {
		panic("operation: scope used after Leave")
	}
	return c.l
}

// Record is the record of an operation ID, the zero P for none.
func (c *Scope[P]) Record(id string) P { return c.held().records[id] }

// Insert records an operation ID's attempt. Admission rules stay with the
// caller until its path moves here.
func (c *Scope[P]) Insert(id string, record P) { c.held().records[id] = record }

// Len is the number of records.
func (c *Scope[P]) Len() int { return len(c.held().records) }

// Records yields every operation ID and its record, in no fixed order.
func (c *Scope[P]) Records() func(func(string, P) bool) {
	l := c.held()
	return func(yield func(string, P) bool) {
		c.held()
		for id, record := range l.records {
			if !yield(id, record) {
				return
			}
		}
	}
}

// State is the ledger's admission state, valid until Leave.
func (c *Scope[P]) State() *ledger.State { return &c.held().state }

// ScratchPending reports a self-test scratch admission in progress.
func (c *Scope[P]) ScratchPending() bool { return c.held().scratchPending() }
