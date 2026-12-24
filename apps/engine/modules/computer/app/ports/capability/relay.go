package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The route of one relay attachment: its values, and the ports of the owners
// that read, mutate and publish for one call of a Chat turn.

// RelayReceipt is the receipt of one delivered result, exactly as it was
// issued. A return is accepted only by comparison with it.
type RelayReceipt struct {
	ReceiptID, HandleID, CallID, RelayBinding, RequestSHA256, OutputSHA256, OutputBytes string
}

// RelayInvocation is the correlation of one relay call with its Chat turn.
type RelayInvocation struct {
	OperationID         string
	Binding             peer.IntentBinding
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

// RelayRoot is the root publication state as an attachment uses it.
type RelayRoot interface {
	IntentRoot
	// Activate activates the exact withdrawn revision.
	Activate(uint64) error
}

// RelayMutations are the write owners trusted composition selected. Without all
// three the relay only reads.
type RelayMutations struct {
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
	Digester   client.MutationDigester
}

// RelayRoute is the route one attachment selected. It is the original owner and
// ceiling, never a retained permission or lease: every call takes its own.
type RelayRoute interface {
	Read(context.Context, RelayInvocation, string) (*RelayContent, error)
	// Select binds a checked mutation to one new attempt under its own lease.
	Select(context.Context, RelayInvocation, RelayMutation, RelayMutations) (RelayOperation, error)
}

// RelayRoutes selects the route of one attachment.
type RelayRoutes func(peer.CurrentTaskAdmission, authority.Participant, authority.Approval) (RelayRoute, error)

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
