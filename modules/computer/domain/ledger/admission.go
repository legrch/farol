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
