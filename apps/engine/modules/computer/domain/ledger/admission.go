package ledger

import "github.com/legrch/farol/apps/engine/modules/computer/domain/identity"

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
// it refuses only for a recovery reservation.
func CheckSettings(s State) Refusal {
	if s.Reserved != "" {
		return Reserved
	}
	return Admitted
}

// AdmitSettings decides one Settings edit admission. It is evaluated in the
// same critical section that inserts the record.
func AdmitSettings(s State, exists bool, size int) Refusal {
	switch {
	case s.Frozen:
		return Frozen
	case s.Reserved != "":
		return Reserved
	case exists:
		return Exists
	case Full(size):
		return Exhausted
	default:
		return Admitted
	}
}

// AdmitConnectorMutation decides one connector mutation admission. Draining
// does not refuse a mutation. It is evaluated in the same critical section
// that inserts the record.
func AdmitConnectorMutation(s State, client identity.Client, exists bool, size int) Refusal {
	switch {
	case s.Frozen:
		return Frozen
	case s.blocks(client):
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

// AdmitConnectorProcess decides one connector process admission. It is
// evaluated in the same critical section that inserts the record.
func AdmitConnectorProcess(s State, client identity.Client, entries Entries, exists bool, size int, participant string, full bool) Refusal {
	active := 0
	entries(func(e Entry) bool {
		// Count preparation and unresolved outcomes too. A missing
		// acknowledgement cannot free a participant's place.
		if !full || e.Missing || e.foreign(client) || e.Phase == Settled {
			return true
		}
		if e.Process != nil && e.Process.Full && e.Process.ParticipantID == participant {
			active++
		}
		return true
	})
	switch {
	case s.Frozen:
		return Frozen
	case s.DrainingFor(client):
		return Draining
	case s.blocks(client):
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
func StartBlocked(s State, client identity.Client) bool {
	return s.Frozen || s.DrainingFor(client) || s.blocks(client)
}
