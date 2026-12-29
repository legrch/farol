package resume

import "context"

// AnsweredCommand says that a product command was answered.
type AnsweredCommand struct{}

// AnsweredResult is its answer.
type AnsweredResult struct{}

// Answered looks again after a command, which may have left a file mark or
// ended one. It does not wait, and before the launch it does nothing: the
// launch looks itself.
func (s *Service) Answered(context.Context, AnsweredCommand) (*AnsweredResult, error) {
	s.observe()
	return &AnsweredResult{}, nil
}
