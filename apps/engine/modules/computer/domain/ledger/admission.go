package ledger

// Refusal is why a ledger refuses an admission. The zero value admits. Each
// entry point maps a refusal to its own existing result; a refusal is never a
// shared wire outcome.
type Refusal uint8

const (
	// Admitted is no refusal.
	Admitted Refusal = iota
	// Frozen: the ledger is frozen for retirement.
	Frozen
	// Reserved: a connector recovery holds the ledger.
	Reserved
	// Staging: a self-test scratch admission is in progress.
	Staging
	// Exists: the operation ID already has a record.
	Exists
	// Exhausted: the ledger is full.
	Exhausted
	// Draining: retirement drains the ledger's processes.
	Draining
	// AtCapacity: the participant already owns its Full command allowance.
	AtCapacity
)

// CheckSettings is the early Settings check, before the approval refresh:
// it refuses only for a recovery reservation or a scratch admission.
func CheckSettings(s State, staging bool) Refusal {
	switch {
	case s.Reserved:
		return Reserved
	case staging:
		return Staging
	default:
		return Admitted
	}
}

// AdmitSettings decides one Settings edit admission. It is evaluated in the
// same critical section that inserts the record.
func AdmitSettings(s State, staging, exists bool, size int) Refusal {
	switch {
	case s.Frozen:
		return Frozen
	case s.Reserved:
		return Reserved
	case staging:
		return Staging
	case exists:
		return Exists
	case Full(size):
		return Exhausted
	default:
		return Admitted
	}
}

// ScratchPending reports a self-test scratch admission in progress: the
// stage, run or preflight is held, or a staged scratch record is pending.
func ScratchPending(stage bool, entries Entries) bool {
	if stage {
		return true
	}
	pending := false
	entries(func(e Entry) bool {
		pending = !e.Missing && e.Scratch && e.Phase == Pending
		return !pending
	})
	return pending
}

// AdmitConnectorMutation decides one connector mutation admission. staging is
// a scratch admission or self-test run the attempt does not own. Draining
// does not refuse a mutation. It is evaluated in the same critical section
// that inserts the record.
func AdmitConnectorMutation(s State, staging, exists bool, size int) Refusal {
	switch {
	case staging:
		return Staging
	case s.Frozen:
		return Frozen
	case s.Reserved:
		return Reserved
	case exists:
		return Exists
	case Full(size):
		return Exhausted
	default:
		return Admitted
	}
}

// MaximumCommandsPerParticipant leaves room for a server, watcher, build
// and diagnostic command, with at most 16 MiB of retained live output.
const MaximumCommandsPerParticipant = 4

// AdmitConnectorProcess decides one connector process admission. staging is
// as for a mutation; a pending staged scratch record also refuses, because
// scratch reserves its admission before its durable prepare. It is evaluated
// in the same critical section that inserts the record.
func AdmitConnectorProcess(s State, staging bool, entries Entries, exists bool, size int, participant string, full bool) Refusal {
	staged := false
	active := 0
	entries(func(e Entry) bool {
		// Count preparation and unresolved outcomes too. A missing
		// acknowledgement cannot free a participant's place.
		if full && !e.Missing && e.Phase != Settled && e.Process != nil && e.Process.Full && e.Process.ParticipantID == participant {
			active++
		}
		staged = !e.Missing && e.Scratch && e.Phase == Pending
		return !staged
	})
	switch {
	case staging || staged:
		return Staging
	case s.Frozen:
		return Frozen
	case s.Draining:
		return Draining
	case s.Reserved:
		return Reserved
	case exists:
		return Exists
	case Full(size):
		return Exhausted
	case active >= MaximumCommandsPerParticipant:
		return AtCapacity
	default:
		return Admitted
	}
}

// StartBlocked reports that a selected process may no longer enter Start:
// retirement or a recovery Open already holds the ledger.
func StartBlocked(s State) bool {
	return s.Frozen || s.Draining || s.Reserved
}
