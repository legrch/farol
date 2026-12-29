package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// VerificationOwner is a slot's participant owner as its verification uses it:
// the challenge preflight, the one-shot attempt and its recorded proof, and the
// current proof.
type VerificationOwner interface {
	CheckVerificationChallenge(context.Context, [32]byte) error
	CurrentVerification(context.Context) (*connector.ConnectorVerification, error)
	BeginVerification(ctx context.Context, digest [32]byte, workspaceID, callID string) error
	BeginCatalogueVerification(ctx context.Context, digest [32]byte, callID string) error
	RecordVerification(context.Context, [32]byte, connector.ConnectorVerification) error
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
	Execution   wire.Execution
	WorkspaceID string
	CallID      string
	Catalogue   bool
}

// ConnectorVerifier reaches the parts of a slot's attachment A that its
// verification needs. VerificationOwner returns nil,
// never a typed nil, when the attachment has no owner. AdmitVerification
// admits the lease of one verification or observation, a catalogue lease
// when catalogue is set, after renewing the approval as every new admission
// does; it never returns a typed nil lease. RefreshSlotApproval renews the
// slot's approval before a new verification. InspectVerification runs the
// one inspection under the lease and refuses an answer to another request.
type ConnectorVerifier[A any] interface {
	VerificationOwner(A) VerificationOwner
	RefreshSlotApproval(ctx context.Context, attachment A) error
	AdmitVerification(ctx context.Context, attachment A, catalogue bool) (VerificationLease, error)
	InspectVerification(ctx context.Context, attachment A, lease VerificationLease, in VerificationInspection) (*folder.VerificationInspected, error)
}

// ConnectorDigester owns the bytes of the connector's evidence. Each digest is
// the hexadecimal SHA-256 of the record as the desktop knows it, field for
// field: a receipt's is disclosed beside it, and a proof's names that proof.
type ConnectorDigester interface {
	ReceiptDigest(wire.VerificationReceipt) (string, error)
	CatalogueReceiptDigest(wire.CatalogueReceipt) (string, error)
}

// CloseDigester owns the bytes of a close's receipt. An original Stop's journal
// keeps the digest and the session compares it.
type CloseDigester interface {
	CloseDigest(connector.CloseReceipt) (string, error)
}

// CheckSlot is the connector's slot as a verification or another call claims it for
// as long as it lasts. It is refused, without waiting, while a start, a drain or
// a change holds the slot, and refuses each of them until released. Checks do
// not refuse each other.
type CheckSlot interface {
	// Check claims it for one call.
	Check() (release func(), ok bool)
	// Send claims it for one call that may lead to a Send. A Stop under way
	// refuses it.
	Send() (release func(), ok bool)
	// Hold claims it as Send for a check that lasts between its calls. ended is called
	// where the owner's Stop or removal ended the hold; it may not wait for a
	// call that claims the slot.
	Hold(ended func()) (release func(), ok bool)
}
