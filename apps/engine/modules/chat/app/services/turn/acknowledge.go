package turn

import "context"

// AcknowledgeCommand says that the result of a retained turn was delivered.
type AcknowledgeCommand struct {
	Handle   string
	ResultID string
}

type AcknowledgeResult struct{}

func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	if err := s.parts.Turns.Acknowledge(ctx, cmd.Handle, cmd.ResultID); err != nil {
		return nil, err
	}
	return &AcknowledgeResult{}, nil
}
