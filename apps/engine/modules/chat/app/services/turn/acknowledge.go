package turn

import "context"

// AcknowledgeCommand says that the result of a retained turn was delivered.
type AcknowledgeCommand struct{ Handle, ResultID string }

type AcknowledgeResult struct{}

func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	held, err := s.find(cmd.Handle)
	if err != nil {
		return nil, err
	}
	if err := held.live.AcknowledgeResult(ctx, held.binding, cmd.ResultID); err != nil {
		return nil, err
	}
	return &AcknowledgeResult{}, nil
}
