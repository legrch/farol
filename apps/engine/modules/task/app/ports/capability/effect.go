package capability

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// HandoffCreation is the start of one new task in the granted project, at the
// revision the caller saw.
type HandoffCreation struct {
	OperationID string
	ProjectID   string
	Revision    string
	Message     string
}

// HandoffStopped is what a stop came to. Ended says that the turn was seen to
// have ended, which a turn may also do by itself; Receipt is that of the stop.
type HandoffStopped struct {
	Ended   bool
	Receipt task.Receipt
}

// HandoffEffects is the one way a change is admitted, stored and sent once,
// whoever asks. An error other than domain.ErrUnknown or ErrHandoffHeld says that
// the call stored nothing.
type HandoffEffects interface {
	// Create starts one worker per OperationID and names its task.
	Create(ctx context.Context, by HandoffParty, creation HandoffCreation) (taskID string, receipt task.Receipt, err error)
	// Follow sends a message to the running turn, or continues an ended one.
	Follow(ctx context.Context, by HandoffParty, effect HandoffEffect) (task.Receipt, error)
	// Stop asks Codex once to interrupt the named turn, then looks whether it
	// ended.
	Stop(ctx context.Context, by HandoffParty, effect HandoffEffect) (HandoffStopped, error)
	// Offered is what the granted actions come to for a task as it stands.
	Offered(ctx context.Context, grant *HandoffGrant, found *repoport.Snapshot) task.Capabilities
}
