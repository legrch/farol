package port

import "context"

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

// ConnectorVerifier reaches the parts of a slot's attachment A that its
// verification and connection check need. VerificationOwner returns nil,
// never a typed nil, when the attachment has no owner.
type ConnectorVerifier[A any] interface {
	VerificationOwner(A) VerificationOwner
}
