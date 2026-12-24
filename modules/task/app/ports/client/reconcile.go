package client

import (
	"context"

	"github.com/legrch/farol/modules/task/domain/task"
)

// NewTurnAnswer is what the history of a thread says about a start whose reply
// was lost.
type NewTurnAnswer string

const (
	// OneNewTurn says the thread has exactly one turn past the known one, and
	// that the lost start made it.
	OneNewTurn NewTurnAnswer = "one"
	// NoNewTurn says the lost start made no turn and never will.
	NoNewTurn NewTurnAnswer = "none"
	// NewTurnUnknown is every other case, also a thread that shows no new turn
	// while the start may still take effect.
	NewTurnUnknown NewTurnAnswer = "unknown"
)

// NewTurn names the turn only when the answer is OneNewTurn.
type NewTurn struct {
	Answer NewTurnAnswer
	TurnID string
}

// TurnFinder reads one exact thread and sends nothing. known names the thread and
// the last turn known before the start was sent, or no turn when the thread had
// none. Whatever cannot be read is NewTurnUnknown, so there is no error.
//
// messageID is the client message ID the lost start was sent with: the operation
// ID of that create or follow-up, which the journal stores before the send. Only
// a start of a task without a Chat parent carries one.
type TurnFinder interface {
	NewTurn(ctx context.Context, binding task.Binding, known task.Reference, messageID string) NewTurn
}
