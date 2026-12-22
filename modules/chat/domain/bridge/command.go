// Package bridge holds the sealed commands and replies of the Chat browser
// bridge and the values they carry. They are consumer-owned values, NOT a wire
// format: the desktop adapter explicitly maps them to the canonical generated
// schema.
package bridge

// Unexported markers close the operation set. Commands are VALUE structs. The
// desktop adapter uses a type switch over these six types, rather than marshaling
// private structs or supplying arbitrary methods/scripts/URLs. Replies must also
// be VALUE structs.
type Command interface{ browserCommand() }

type PrepareCommand struct {
	Target         Target
	Lease          Lease
	DeadlineMillis uint64
}

type VerifySendCommand struct {
	Required                                          RequiredControls
	Binding                                           Binding
	Requested                                         Selection
	PreviousUserTurnID, PreviousReplyID, IntentDigest string
	DeadlineMillis                                    uint64
}

type SendCommand struct {
	Binding              Binding
	Verification         Verification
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
