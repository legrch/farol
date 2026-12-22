package accountapproval

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/port"
)

// Owners opens one Service per conversation behind the account owner port. Gate
// supplies the dedicated serialization of each one.
type Owners struct{ Gate func() port.Gate }

func (o Owners) Open(scope port.AccountScope, clock port.AccountClock) (port.AccountOwner, error) {
	s, err := New(scope, o.Gate(), clock)
	if err != nil {
		return nil, err
	}
	return owner{s}, nil
}

type owner struct{ *Service }

// Approve returns no interface value on refusal: a typed nil grant would read
// as a grant.
func (o owner) Approve(ctx context.Context, approvalID string, expectedRevision uint64, observation port.AccountObservation) (port.AccountGrant, error) {
	grant, err := o.Service.Approve(ctx, approvalID, expectedRevision, observation)
	if err != nil {
		return nil, err
	}
	return grant, nil
}
