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
	// that it opens with the message of the lost start.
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
// sent reports whether a text is the message of the lost start. The journal keeps
// no message, only a digest over the whole intention, so its owner computes that
// digest for the text as it did for the send and compares the two.
type TurnFinder interface {
	NewTurn(ctx context.Context, binding task.Binding, known task.Reference, sent func(message string) bool) NewTurn
}
