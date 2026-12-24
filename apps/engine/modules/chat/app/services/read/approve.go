package read

import (
	"context"

	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
)

// ApproveCommand is the owner's explicit confirmation of the account the page
// showed, for one preview.
type ApproveCommand struct {
	OperationID, ID string
	PrincipalKey    string
	Seen            domainapproval.AccountObservation
}

// ApproveResult reports the known confirmation.
type ApproveResult struct{}

// approval is one confirmation and what came of it.
type approval struct {
	principal string
	seen      domainapproval.AccountObservation
	err       error
}

// Approve records the confirmation once. The same one is answered as the first
// was, also where that is unknown; another one is refused.
func (s *Service) Approve(ctx context.Context, cmd ApproveCommand) (*ApproveResult, error) {
	held, err := s.take()
	if err != nil {
		return nil, err
	}
	defer func() { s.release(held) }()
	if held == nil || held.id != cmd.ID || held.given || held.kept {
		return nil, rules.ErrAccount
	}
	if held.approval == nil {
		next := &approval{principal: cmd.PrincipalKey, seen: cmd.Seen}
		next.err = s.parts.Intents.Approve(ctx, cmd.OperationID, held.receipt, cmd.PrincipalKey, cmd.Seen)
		held.approval = next
	}
	if held.approval.principal != cmd.PrincipalKey || held.approval.seen != cmd.Seen {
		return nil, rules.ErrAccount
	}
	if held.approval.err != nil {
		return nil, held.approval.err
	}
	return &ApproveResult{}, nil
}
