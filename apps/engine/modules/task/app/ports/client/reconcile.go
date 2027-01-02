package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// TurnFinder reads one exact thread for what became of a send whose reply was
// lost, and sends nothing.
//
// FindNewTurn returns the ID of the only turn after Known if it proves
// that the lost start made it. Nil means the client completed a
// valid read without exactly one such turn. It never says that there will be
// none: a server that accepted a start may run it at any later time. A read that
// failed or could not be made is an error that wraps domain.ErrUnknown.
//
// FindSteering returns the message ID when a
// user message of the turn has the ID. Nil means a read of the whole turn,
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
	Lifecycle(context.Context, LifecycleParams) (task.Lifecycle, error)
	FindNewTurn(context.Context, FindNewTurnParams) (*string, error)
	FindSteering(context.Context, FindSteeringParams) (*string, error)
}

type LifecycleParams struct {
	Binding task.Binding
	Turn    task.Reference
}

type FindNewTurnParams struct {
	Binding   task.Binding
	Known     task.Reference
	MessageID string
}

type FindSteeringParams struct {
	Binding   task.Binding
	Turn      task.Reference
	MessageID string
}
