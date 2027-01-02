package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// ApprovalStatus is the consumer-owned view of the access Store's protected
// approval state: its revision, the published generation and whether an
// approval is present. It is a plain value copied at the Store boundary.
type ApprovalStatus struct {
	Revision        uint64
	Generation      uint64
	ApprovalPresent bool
}

type UpdateApprovalWithPublicationParams struct {
	Approval ApprovalParams
	Publish  func(func() error) error
}

// Publications is the access Store as the root publication owner uses
// it. Every method reads the Store the root holds when it is called.
//
// WithOwnerApproval exposes the sole owner's protected approval under the
// Store gate. UpdateApprovalWithPublication runs the final publication
// callback under the Store gate. OutcomeUnknown classifies a Store error whose
// effect may have happened.
type Publications interface {
	AccessRepository
	ReadApprovalStatus(context.Context) (ApprovalStatus, error)
	UpdateApproval(context.Context, ApprovalParams) error
	WithOwnerApproval(context.Context, func(ApprovalStatus, *authority.Approval) error) error
	UpdateApprovalWithPublication(context.Context, UpdateApprovalWithPublicationParams) error
	OutcomeUnknown(error) bool
}

type ApprovalParams struct {
	Revision uint64
	Approval authority.Approval
}
