package approval

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Owners opens one Service per conversation behind the account owner port. Gate
// supplies the dedicated serialization of each one.
type Owners struct{ Gate func() domainowner.Gate }

func (o Owners) Open(scope client.AccountScope, clock client.AccountClock) (client.AccountOwner, error) {
	s, err := New(scope, o.Gate(), clock)
	if err != nil {
		return nil, err
	}
	return owner{s}, nil
}

// owner answers the port's positional shape from the service operations.
type owner struct{ service *Service }

// Approve returns no interface value on refusal: a typed nil grant would read
// as a grant.
func (o owner) Approve(ctx context.Context, approvalID string, expectedRevision uint64, observation approval.AccountObservation) (client.AccountGrant, error) {
	approved, err := o.service.Approve(ctx, ApproveCommand{ApprovalID: approvalID, ExpectedRevision: expectedRevision, Observation: observation})
	if err != nil {
		return nil, err
	}
	return approved.Grant, nil
}

func (o owner) Revision(ctx context.Context) (uint64, error) {
	read, err := o.service.Revision(ctx, RevisionQuery{})
	if err != nil {
		return 0, err
	}
	return read.Revision, nil
}

func (o owner) Revoke(ctx context.Context, expectedRevision uint64) (uint64, error) {
	revoked, err := o.service.Revoke(ctx, RevokeCommand{ExpectedRevision: expectedRevision})
	if err != nil {
		return 0, err
	}
	return revoked.Revision, nil
}
