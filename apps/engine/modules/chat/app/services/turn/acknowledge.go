package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// AcknowledgeTurnCommand says that the result of a retained turn was delivered.
type AcknowledgeTurnCommand struct {
	Handle   string
	ResultID string
}

func (s *Service) AcknowledgeTurn(ctx context.Context, cmd AcknowledgeTurnCommand) error {
	return s.parts.Turns.Acknowledge(ctx, capabilityport.AcknowledgeParams{
		Handle:   cmd.Handle,
		ResultID: cmd.ResultID,
	})
}
