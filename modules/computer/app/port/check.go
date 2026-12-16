package port

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/connector"
)

// CheckStore reads the access Store's current approval for a connection
// check: its computer generation and whether an approval is present.
type CheckStore interface {
	ApprovalGeneration(context.Context) (generation uint64, present bool, err error)
}

// VerificationOwner is a slot's participant owner as its verification and
// connection check use it: the challenge preflight, the one-shot attempt and
// its recorded proof, and the current proof.
type VerificationOwner interface {
	CheckVerificationChallenge(context.Context, [32]byte) error
	CurrentVerification(context.Context) (*ConnectorVerification, error)
	BeginVerification(ctx context.Context, digest [32]byte, workspaceID, callID string) error
	BeginCatalogueVerification(ctx context.Context, digest [32]byte, callID string) error
	RecordVerification(context.Context, [32]byte, ConnectorVerification) error
}

// VerificationLease is the one execution lease that encloses a
// verification's inspection and final disclosure. The inspection and the
// disclosure read through it as their access repository; Binding is the
// task binding the lease admitted.
type VerificationLease interface {
	ExecutionAccessRepository
}

// VerificationInspection is the one inspection of a verification: the
// workspace subtree of WorkspaceID, or the explicitly empty catalogue, for
// the slot's execution and the caller's call ID.
type VerificationInspection struct {
	Execution   connector.Execution
	WorkspaceID string
	CallID      string
	Catalogue   bool
}

// VerificationInspected is what the inspection answered for exactly that
// request.
type VerificationInspected struct {
	WorkspaceID string
	CallID      string
}

// VerificationDisclosure is the verification state a slot's edge built and
// checked inside the lease; the service hands it back unopened and the edge
// encodes it. Observed is the same state as an observation reports it, with
// the check ID the observation echoes.
type VerificationDisclosure interface {
	Observed(checkID *string) VerificationDisclosure
}

// ConnectorVerifier reaches the parts of a slot's attachment A that its
// verification and connection check need. VerificationOwner returns nil,
// never a typed nil, when the attachment has no owner. AdmitVerification
// admits the lease of one verification or observation, a catalogue lease
// when catalogue is set, after renewing the approval as every new admission
// does; it never returns a typed nil lease. RefreshSlotApproval renews the
// slot's approval before a new verification. InspectVerification runs the
// one inspection under the lease and refuses an answer to another request.
// Disclose builds the slot's
// verification state for binding and execution from the owner's current
// proof and passes it through the lease's final disclosure.
type ConnectorVerifier[A any] interface {
	VerificationOwner(A) VerificationOwner
	RefreshSlotApproval(ctx context.Context, attachment A) error
	AdmitVerification(ctx context.Context, attachment A, catalogue bool) (VerificationLease, error)
	InspectVerification(ctx context.Context, attachment A, lease VerificationLease, in VerificationInspection) (*VerificationInspected, error)
	Disclose(ctx context.Context, attachment A, lease VerificationLease, binding connector.Binding, execution connector.Execution) (VerificationDisclosure, error)
}
