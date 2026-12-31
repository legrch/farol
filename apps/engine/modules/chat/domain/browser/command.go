package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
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
	Lease          Lease
	DeadlineMillis uint64
}

type VerifySendCommand struct {
	Required                                          selection.RequiredControls
	Binding                                           Binding
	Requested                                         selection.Selection
	PreviousUserTurnID, PreviousReplyID, IntentDigest string
	DeadlineMillis                                    uint64
}

type SendCommand struct {
	Binding              Binding
	Verification         SendVerification
	IntentDigest, Prompt string
	DeadlineMillis       uint64
}

type ObserveCommand struct {
	Binding        Binding
	AfterSequence  uint64
	Limit          int
	DeadlineMillis uint64
}

type CancelCommand struct {
	Binding        Binding
	DeadlineMillis uint64
}

type DisposeCommand struct {
	Lease          Lease
	DeadlineMillis uint64
}

func (PrepareCommand) browserCommand() {}

func (VerifySendCommand) browserCommand() {}

func (SendCommand) browserCommand() {}

func (ObserveCommand) browserCommand() {}

func (CancelCommand) browserCommand() {}

func (DisposeCommand) browserCommand() {}
