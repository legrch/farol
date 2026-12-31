// Package browser holds what Chat says to and hears from its browser over one
// binding of a turn: the commands and replies, the observation page and the Send
// witness, with the rules that judge them.
// They are not independently authored Desktop wire schemas.
package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Unexported markers close the operation set of the Chat browser bridge. The
// commands and replies are consumer-owned values, NOT a wire format: the typed
// adapter explicitly maps them to the canonical generated schema. Commands are
// VALUE structs. The typed adapter uses a type switch over these six types,
// rather than marshaling private structs or supplying arbitrary
// methods/scripts/URLs. Replies must also be VALUE structs.
type Command interface{ browserCommand() }

type PrepareCommand struct {
	Target         conversation.Target
	Lease          turn.Reservation
	DeadlineMillis uint64
}

type VerifySendCommand struct {
	Required                                          selection.RequiredControls
	Binding                                           turn.Binding
	Requested                                         selection.Selection
	PreviousUserTurnID, PreviousReplyID, IntentDigest string
	DeadlineMillis                                    uint64
}

// SendCommand carries the prompt only for its Send: it is never an Activity or
// journal field. The desktop checks the exact binding and the inserted bytes
// before its one Send.
type SendCommand struct {
	Binding              turn.Binding
	Verification         SendVerification
	IntentDigest, Prompt string
	DeadlineMillis       uint64
}

type ObserveCommand struct {
	Binding       turn.Binding
	AfterSequence uint64
	// Limit zero selects MaxObserveEvents; a page can never exceed that cap.
	Limit          int
	DeadlineMillis uint64
}

type CancelCommand struct {
	Binding        turn.Binding
	DeadlineMillis uint64
}

// DisposeCommand is tied to the lease even when no document was bound.
type DisposeCommand struct {
	Lease          turn.Reservation
	DeadlineMillis uint64
}

func (PrepareCommand) browserCommand() {}

func (VerifySendCommand) browserCommand() {}

func (SendCommand) browserCommand() {}

func (ObserveCommand) browserCommand() {}

func (CancelCommand) browserCommand() {}

func (DisposeCommand) browserCommand() {}
