package process

import (
	"cmp"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// OwnedState is what is known of a command that is not proven to have ended.
type OwnedState string

const (
	OwnedRunning OwnedState = "running"
	// OwnedStopping: a stop is on its way to the command.
	OwnedStopping OwnedState = "stopping"
	// OwnedRequested: the command took the stop and has not ended yet.
	OwnedRequested OwnedState = "requested"
	// OwnedExited: the command ended, and what it started may not have.
	OwnedExited OwnedState = "exited"
	// OwnedUnknown: nobody can tell, and no stop is sent any more.
	OwnedUnknown OwnedState = "unknown"
)

// OwnedCommand is one command as its owner sees it. Text is the masked line
// of the command, empty where it may not be shown.
type OwnedCommand struct {
	Client      identity.Client
	OperationID string
	Text        string
	Folder      string
	StartedAt   int64
	State       OwnedState
	CanStop     bool
}

// OwnedCommands keeps the 50 rows of the answer, those that can be stopped before
// any other, and puts the oldest live commands first, with ties by operation and client.
func OwnedCommands(all []OwnedCommand) (shown []OwnedCommand, more bool) {
	slices.SortFunc(all, byAge)
	slices.SortStableFunc(all, func(a, b OwnedCommand) int {
		switch {
		case a.CanStop == b.CanStop:
			return 0
		case a.CanStop:
			return -1
		default:
			return 1
		}
	})
	shown = all[:min(50, len(all))]
	slices.SortFunc(shown, byAge)
	return shown, len(all) > 50
}

func byAge(a, b OwnedCommand) int {
	if (a.State == OwnedExited) != (b.State == OwnedExited) {
		if a.State == OwnedExited {
			return 1
		}
		return -1
	}
	if a.StartedAt != b.StartedAt {
		return cmp.Compare(a.StartedAt, b.StartedAt)
	}
	if a.OperationID != b.OperationID {
		return cmp.Compare(a.OperationID, b.OperationID)
	}
	return cmp.Compare(a.Client.Stored(), b.Client.Stored())
}
