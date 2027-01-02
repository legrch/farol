package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// AcknowledgeCommand says that the result of a retained turn was delivered.
type AcknowledgeCommand struct {
	Handle   string
	ResultID string
}

func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) error {
	return s.parts.Turns.Acknowledge(ctx, capabilityport.AcknowledgeParams{
		Handle:   cmd.Handle,
		ResultID: cmd.ResultID,
	})
}
