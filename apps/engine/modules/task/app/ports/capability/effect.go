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
	Create(context.Context, CreateParams) (*CreateResult, error)
	// Follow sends a message to the running turn, or continues an ended one.
	Follow(context.Context, FollowParams) (task.Receipt, error)
	// Stop asks Codex once to interrupt the named turn, then looks whether it
	// ended.
	Stop(context.Context, StopParams) (HandoffStopped, error)
	// Offered is what the granted actions come to for a task as it stands.
	Offered(context.Context, OfferedParams) task.Capabilities
}

type CreateParams struct {
	Party    HandoffParty
	Creation HandoffCreation
}

type CreateResult struct {
	TaskID  string
	Receipt task.Receipt
}

type FollowParams struct {
	Party  HandoffParty
	Effect HandoffEffect
}

type StopParams struct {
	Party  HandoffParty
	Effect HandoffEffect
}

type OfferedParams struct {
	Grant *HandoffGrant
	Found *repoport.Snapshot
}

type LaunchObserver interface {
	Launched()
}
