package port

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/authority"
)

// The relay joins one live Chat turn to Computer: one read or mutation per
// relay call, and the receipt of its return. These are its values and the ports
// of its owner.

// RelayReceipt is the receipt of one delivered result, exactly as it was
// issued. A return is accepted only by comparison with it.
type RelayReceipt struct {
	ReceiptID, HandleID, CallID, RelayBinding, RequestSHA256, OutputSHA256, OutputBytes string
}

// RelayInvocation is the correlation of one relay call with its Chat turn.
type RelayInvocation struct {
	OperationID         string
	Binding             IntentBinding
	CallID, WorkspaceID string
}

// RelayContent is one file read back for a relay call. Paged reports that the
// read returned only a page of the file.
type RelayContent struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
	Text                              string
	Bytes                             uint64
	SHA256                            string
	Paged                             bool
}

// RelayChat selects the live Chat turn behind one handle.
type RelayChat interface {
	Select(string) (RelayTurn, error)
}

// RelayConversation is the identity of the original conversation handle. Its
// values are comparable and equal only for that one handle; no ID rebuilds it.
type RelayConversation any

// RelayTurn is one selected Chat turn.
type RelayTurn interface {
	Conversation() RelayConversation
	// Binding is the identity the handle was registered with.
	Binding() IntentBinding
	// Correlate reads the live correlation of the turn.
	Correlate(context.Context) (RelayCorrelation, error)
	// Open captures the current-turn owner of this handle.
	Open() (RelayAdmission, error)
	// Begin records the call's Computer request durably in Chat.
	Begin(context.Context, RelayCorrelation, string) (RelayCall, error)
}

// RelayCorrelation is the correlation Chat published for one turn.
type RelayCorrelation interface {
	Binding() IntentBinding
}

// RelayAdmission is the captured current-turn owner of one handle.
type RelayAdmission interface {
	// Check refuses unless the binding is still the current turn.
	Check(context.Context, IntentBinding) error
	// Guard is the owner as a route's admission.
	Guard() (CurrentTaskAdmission, error)
}

// RelayCall is one durable Computer request of a turn. It has no retry.
type RelayCall interface {
	// Return tells Chat that the call's result was returned to the host.
	Return(context.Context) error
}

// RelayRoot is the root publication state as an attachment uses it.
type RelayRoot interface {
	IntentRoot
	// Activate activates the exact withdrawn revision.
	Activate(uint64) error
}

// RelayStore is the access Store as an attachment uses it.
type RelayStore interface {
	IntentStore
	// OutcomeUnknown reports a Store error whose effect may have happened.
	OutcomeUnknown(error) bool
}

// RelayMutations are the write owners trusted composition selected. Without all
// three the relay only reads.
type RelayMutations struct {
	Repository MutationRepository
	Native     MutableWorkspace
	Digester   MutationDigester
}

// RelayRoute is the route one attachment selected. It is the original owner and
// ceiling, never a retained permission or lease: every call takes its own.
type RelayRoute interface {
	Read(context.Context, RelayInvocation, string) (*RelayContent, error)
	// Select binds a checked mutation to one new attempt under its own lease.
	Select(context.Context, RelayInvocation, RelayMutation, RelayMutations) (RelayOperation, error)
}

// RelayRoutes selects the route of one attachment.
type RelayRoutes func(CurrentTaskAdmission, authority.Participant, authority.Approval) (RelayRoute, error)

// RelayMutation is one requested mutation, opaque to the relay.
type RelayMutation interface {
	// Check validates the whole request of one turn before anything durable.
	Check(context.Context, RelayInvocation) error
}

// RelayOperation is one retained attempt: its lease, request and service.
type RelayOperation interface {
	Execute(context.Context) (RelayOutcome, error)
	// Read observes the same attempt and dispatches nothing.
	Read(context.Context) (RelayOutcome, error)
}

// RelayOutcome is the response of one attempt.
type RelayOutcome interface {
	// Published reports the phase of the attempt and how far it was published.
	Published() (phase, publication string)
}
