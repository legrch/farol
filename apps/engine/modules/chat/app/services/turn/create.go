package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// CreateCommand is one new turn. Previous names the handle it follows; without one
// the turn begins a conversation. The caller has validated the operation ID.
type CreateCommand struct {
	OperationID string
	SessionID   string
	Previous    *string
	Prompt      string
	Required    selection.RequiredControls
	Selection   selection.Selection
	Resolution  selection.ModelResolution
}

// CreateResult names the admitted turn.
type CreateResult struct {
	Handle  string
	Binding turn.TurnBinding
}

// Create admits one turn. After an error the turn may exist.
func (s *Service) Create(ctx context.Context, cmd CreateCommand) (*CreateResult, error) {
	createResult, err := s.parts.Turns.Create(ctx, capabilityport.NewTurn{
		OperationID: cmd.OperationID,
		SessionID:   cmd.SessionID,
		Previous:    cmd.Previous,
		Prompt:      cmd.Prompt,
		Required:    cmd.Required,
		Selection:   cmd.Selection,
		Resolution:  cmd.Resolution,
	})
	if err != nil {
		return nil, err
	}
	handle, binding := createResult.Handle, createResult.Binding
	return &CreateResult{
		Handle:  handle,
		Binding: binding,
	}, nil
}
