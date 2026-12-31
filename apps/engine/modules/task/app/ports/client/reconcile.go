package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// TurnFinder reads one exact thread for what became of a send whose reply was
// lost, and sends nothing.
//
// NewTurn looks for the turn of a start. known names the thread and the last turn
// known before that start was sent, or no turn when the thread had none.
//
// found says that the thread has exactly one turn past the known one and that the
// lost start made it, and turnID names it only then. Not found is a complete,
// valid read without exactly one such turn. It never says that there will be
// none: a server that accepted a start may run it at any later time. A read that
// failed or could not be made is an error that wraps domain.ErrUnknown.
//
// Steered looks in one turn for a message that steered it. found says that a
// user message of the turn has the ID. Not found is a read of the whole turn,
// or of as much of a longer one as the client ever reads, without it, which does
// not say that Codex never had the message. A read that
// failed, was cut short or could not be made is an error that wraps
// domain.ErrUnknown, and so is the look of a selection that was never measured. A
// selection measured as unable to name a message is domain.ErrUnsupported.
//
// Lifecycle reads where one exact turn stands and none of its items. A look for
// a message of a turn follows it over the same connection, which a turn whose
// items are too large to be read must not have ended first.
//
// messageID is the client message ID the lost send was made with: the operation
// ID, which the journal stores before the send. Only a task without a Chat parent
// carries one.
type TurnFinder interface {
	Lifecycle(ctx context.Context, binding task.Binding, turn task.Reference) (task.Lifecycle, error)
	NewTurn(ctx context.Context, binding task.Binding, known task.Reference, messageID string) (turnID string, found bool, err error)
	Steered(ctx context.Context, binding task.Binding, turn task.Reference, messageID string) (found bool, err error)
}
