package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// CreateCommand is one new turn. Previous names the handle it follows; without one
// the turn begins a conversation. The caller has validated the operation ID.
type CreateCommand struct {
	OperationID, SessionID string
	Previous               *string
	Prompt                 string
	Required               selection.RequiredControls
	Selection              selection.Selection
	Resolution             selection.ModelResolution
}

// CreateResult names the admitted turn.
type CreateResult struct {
	Handle  string
	Binding turn.TurnBinding
}

// Create admits one turn. The claim and the whole admission share one critical
// section. After an error the turn may exist.
func (s *Service) Create(ctx context.Context, cmd CreateCommand) (*CreateResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if err := s.claim(ctx, cmd.OperationID); err != nil {
		return nil, err
	}
	return s.admit(ctx, cmd, nil)
}
