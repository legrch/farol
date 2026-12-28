package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// CheckRecords is the settings document's owner as a connection check asks it.
type CheckRecords interface {
	// Current is the document, nil where the settings cannot be shown. It waits
	// for no turn.
	Current(context.Context) *document.Object
}

// CheckProcess is the connector process as a connection check asks about it.
type CheckProcess interface {
	// Serving reports a client under way whose end was not seen. One that ended
	// is under way until a Stop settles it, and answers nothing.
	Serving(context.Context) bool
	// Unconfirmed reports an earlier process effect of unknown outcome, or a
	// client whose end was not seen.
	Unconfirmed(context.Context) bool
}

// CheckClaims are the single-use claims of the challenges as a connection check
// asks them.
type CheckClaims interface {
	// Claimed reports whether the challenge is consumed.
	Claimed(challengeSHA256 string) (bool, error)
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

// ConnectorVerifier reaches the parts of a slot's attachment A that its
// verification and connection check need. VerificationOwner returns nil,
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
	InspectVerification(ctx context.Context, attachment A, lease VerificationLease, in VerificationInspection) (*VerificationInspected, error)
}

// ConnectorDigester owns the bytes of the connector's evidence. Each digest is
// the hexadecimal SHA-256 of the record as the desktop knows it, field for
// field: a receipt's is disclosed beside it, and a proof's names that proof in
// a connection check's scope and receipt.
type ConnectorDigester interface {
	ReceiptDigest(connector.VerificationReceipt) (string, error)
	CatalogueReceiptDigest(connector.CatalogueReceipt) (string, error)
	ProofDigest(ConnectorVerification) (string, error)
}

// CloseDigester owns the bytes of a close's receipt. An original Stop's journal
// keeps the digest and the session compares it.
type CloseDigester interface {
	CloseDigest(connector.CloseReceipt) (string, error)
}

// ConnectionCheckNative is the connector's evidence for the owner of the
// connection checks: the current slot's observation, and the one-shot rights of
// the check that owner has recorded.
type ConnectionCheckNative interface {
	CurrentConnectionCheck(context.Context) (client.ConnectionCheckBinding, error)
	ArmOriginalStatusCheck(context.Context, string, string, connector.Scope) error
	RecordOriginalStatusSend(context.Context, string, connector.Scope) error
	ConfirmOriginalConnectionCheck(context.Context, string, connector.Scope) (string, error)
	RetireOriginalConnectionCheck(context.Context, string, connector.Scope) error
}

// ConnectorVerification is one content-free observation from this exact live
// owner. Root records it only after List, or an explicitly empty Catalogue,
// succeeds and its final disclosure guard passes. Catalogue proves no file access.
// It contains no entries or restored proof.
type ConnectorVerification struct {
	Host            repo.ConnectorHost
	Binding         peer.TaskBinding
	ChallengeDigest [32]byte
	WorkspaceID     string
	CallID          string
	EntryCount      uint32
	Truncated       bool
	Catalogue       bool
}

// CheckSlot is the connector's slot as a check or a verification claims it for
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
