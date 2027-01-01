package process

import (
	"cmp"
	"slices"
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

// OwnedCommand is one Full command as its owner sees it. Text is the masked line
// of the command, empty where it may not be shown.
type OwnedCommand struct {
	OperationID, Text, Folder string
	StartedAt                 int64
	State                     OwnedState
	CanStop                   bool
}

// OwnedCommands puts the oldest live commands first and breaks ties by operation.
func OwnedCommands(all []OwnedCommand) (shown []OwnedCommand, more bool) {
	slices.SortFunc(all, func(a, b OwnedCommand) int {
		if (a.State == OwnedExited) != (b.State == OwnedExited) {
			if a.State == OwnedExited {
				return 1
			}
			return -1
		}
		if a.StartedAt != b.StartedAt {
			return cmp.Compare(a.StartedAt, b.StartedAt)
		}
		return cmp.Compare(a.OperationID, b.OperationID)
	})
	return all[:min(50, len(all))], len(all) > 50
}
