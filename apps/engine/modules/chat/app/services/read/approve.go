package read

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// ApproveCommand is the owner's explicit confirmation of the account the page
// showed, for one preview.
type ApproveCommand struct {
	OperationID  string
	ID           string
	PrincipalKey string
	Seen         approval.AccountObservation
}

// ApproveResult reports the known confirmation.
type ApproveResult struct{}

// Approve records the confirmation once. The same one is answered as the first
// was, also where that is unknown; another one is refused.
func (s *Service) Approve(ctx context.Context, cmd ApproveCommand) (*ApproveResult, error) {
	held, err := s.parts.Previews.Take()
	if err != nil {
		return nil, err
	}
	defer func() { s.parts.Previews.Release(held) }()
	if held == nil || held.ID != cmd.ID || held.Given || held.Kept {
		return nil, domain.ErrAccountUnconfirmed
	}
	if held.Approval == nil {
		next := &capabilityport.PreviewApproval{
			Principal: cmd.PrincipalKey,
			Seen:      cmd.Seen,
		}
		next.Err = s.parts.Intents.Approve(ctx, cmd.OperationID, held.Receipt, cmd.PrincipalKey, cmd.Seen)
		held.Approval = next
	}
	if held.Approval.Principal != cmd.PrincipalKey || held.Approval.Seen != cmd.Seen {
		return nil, domain.ErrAccountUnconfirmed
	}
	if held.Approval.Err != nil {
		return nil, held.Approval.Err
	}
	return &ApproveResult{}, nil
}
