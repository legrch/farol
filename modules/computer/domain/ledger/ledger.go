// Package ledger holds the rules of the Computer operation ledger: the
// bounded set of original mutation, process and scratch attempts of one
// backend lifetime. It knows record phases, the ceiling, which admissions a
// ledger refuses and how settled it is for a connector recovery. It holds no
// records and takes no lock; the operation service owns both.
package ledger

// Capacity is the most records one ledger keeps, settled ones included. It
// stays until mutation-history retention bounds the on-disk inventory.
const Capacity = 4096

// Full reports that a ledger holding size records admits no other.
func Full(size int) bool { return size >= Capacity }

// Phase is where one recorded attempt stands.
type Phase uint8

const (
	// Pending is an admitted attempt with no outcome yet.
	Pending Phase = iota
	// Settled is an attempt with a known, retained outcome.
	Settled
	// Unsettled is a finished attempt whose outcome is not known to be
	// settled. It never becomes retryable; only an observed durable result
	// settles it.
	Unsettled
)

// PhaseOf reads the phase of a record kept as a pending and a settled flag.
// A pending record is Pending whatever its settled flag says.
func PhaseOf(pending, settled bool) Phase {
	switch {
	case pending:
		return Pending
	case settled:
		return Settled
	default:
		return Unsettled
	}
}

// Outcome ends one pending attempt: the error its caller saw, if any, and
// whether its outcome is settled.
type Outcome struct {
	Failure error
	Settled bool
}

// Phase is the phase an attempt ends in.
func (o Outcome) Phase() Phase {
	if o.Settled {
		return Settled
	}
	return Unsettled
}

// State is the ledger's own admission state.
type State struct {
	// Frozen refuses every new admission for retirement; it never thaws.
	Frozen bool
	// Draining refuses new processes while retirement drains them.
	Draining bool
	// Reserved holds the ledger for one connector recovery Open.
	Reserved bool
	// Retired is the retirement refusal once one was decided.
	Retired error
}

// Process is the state of a record's original process as the ledger's
// rules read it.
type Process struct {
	// Unknown: its cancel or collection is uncertain, its publication was
	// attempted without an acknowledgement, or it has no collector.
	Unknown bool
	// Busy: it is being cancelled, captured or still collected.
	Busy bool
}

// Entry is one record as the ledger's rules read it.
type Entry struct {
	// Missing is a key without a record.
	Missing bool
	Phase   Phase
	// Scratch is a staged self-test scratch attempt.
	Scratch bool
	// Process is the original process of a process record, nil otherwise.
	Process *Process
}

// Entries yields entries until yield returns false.
type Entries func(yield func(Entry) bool)
