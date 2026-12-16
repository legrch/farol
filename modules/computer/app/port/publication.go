package port

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/authority"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
)

// ApprovalStatus is the consumer-owned view of the access Store's protected
// approval state: its revision, the published generation and whether an
// approval is present. It is a plain value copied at the Store boundary.
type ApprovalStatus struct {
	Revision, Generation uint64
	ApprovalPresent      bool
}

// PublicationStore is the access Store as the root publication owner uses
// it. Every method reads the Store the root holds when it is called.
//
// WithOwnerApproval exposes the sole owner's protected approval under the
// Store gate; a Store without that read refuses. Renewable reports whether
// the Store can publish an approval renewal at all, so a refresh refuses
// before its claim when it cannot. UpdateApprovalWithPublication runs the
// final publication callback under the Store gate. TransitionEffectSnapshot
// is the exact original-intent read of a continuity withdrawal; a Store
// without it refuses. OutcomeUnknown classifies a Store error whose effect
// may have happened.
type PublicationStore interface {
	AccessRepository
	Status(context.Context) (ApprovalStatus, error)
	UpdateApproval(context.Context, uint64, authority.Approval) error
	WithOwnerApproval(context.Context, func(ApprovalStatus, *authority.Approval) error) error
	Renewable() bool
	UpdateApprovalWithPublication(context.Context, uint64, authority.Approval, func(func() error) error) error
	TransitionEffectSnapshot(context.Context, string, journal.Phase, journal.Receipt) (ApprovalStatus, error)
	OutcomeUnknown(error) bool
}

// PublicationCodec owns the bytes of a publication receipt. ApprovalDigest
// is the receipt's digest of one published approval.
type PublicationCodec interface {
	ApprovalDigest(authority.Approval) (string, error)
}

// PublicationIdentity is the exact root identity a publication and its
// renewal belong to: the profile and backend lifetime, and the owner and
// Computer the approval names.
type PublicationIdentity struct {
	ProfileID, BackendGeneration string
	OwnerID, ComputerID          string
}
