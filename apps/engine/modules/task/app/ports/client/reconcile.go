package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// TurnFinder reads one exact thread for the turn of a start whose reply was lost,
// and sends nothing. known names the thread and the last turn known before that
// start was sent, or no turn when the thread had none.
//
// found says that the thread has exactly one turn past the known one and that the
// lost start made it, and turnID names it only then. Not found is a complete,
// valid read without exactly one such turn. It never says that there will be
// none: a server that accepted a start may run it at any later time. A read that
// failed or could not be made is an error that wraps task.ErrUnknown.
//
// messageID is the client message ID the lost start was sent with: the operation
// ID of that create or follow-up, which the journal stores before the send. Only
// a start of a task without a Chat parent carries one.
type TurnFinder interface {
	NewTurn(ctx context.Context, binding task.Binding, known task.Reference, messageID string) (turnID string, found bool, err error)
}
