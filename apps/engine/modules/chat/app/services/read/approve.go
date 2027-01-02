package read

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// ApprovePreviewCommand is the owner's explicit confirmation of the account the page
// showed, for one preview.
type ApprovePreviewCommand struct {
	OperationID  string
	ID           string
	PrincipalKey string
	Seen         approval.AccountObservation
}

// ApprovePreview records the confirmation once. The same one is answered as the first
// was, also where that is unknown; another one is refused.
func (s *Service) ApprovePreview(ctx context.Context, cmd ApprovePreviewCommand) error {
	held, err := s.parts.Previews.FindAndHold()
	if err != nil {
		return err
	}
	defer func() { s.parts.Previews.Release(held) }()
	if held == nil || held.ID != cmd.ID || held.Given || held.Kept {
		return domain.ErrAccountUnconfirmed
	}
	if held.Approval == nil {
		next := &capabilityport.PreviewApproval{
			Principal: cmd.PrincipalKey,
			Seen:      cmd.Seen,
		}
		next.Err = s.parts.Intents.Approve(ctx, peerport.ApproveParams{
			Operation: cmd.OperationID,
			Receipt:   held.Receipt,
			Principal: cmd.PrincipalKey,
			Seen:      cmd.Seen,
		})
		held.Approval = next
	}
	if held.Approval.Principal != cmd.PrincipalKey || held.Approval.Seen != cmd.Seen {
		return domain.ErrAccountUnconfirmed
	}
	return held.Approval.Err
}
