package settings

import "context"

// ReleaseCommand ends the hold of one admitted edit.
type ReleaseCommand struct{ OperationID string }

// ReleaseResult is its answer.
type ReleaseResult struct{ Outcome }

// Release is the writer's hold ending after the effect's outcome; a repeated
// release, or one without a hold, does nothing. It waits for no turn: the
// caller of a completed edit is waiting, and a change under way may take long.
func (s *Service) Release(ctx context.Context, command ReleaseCommand) (*ReleaseResult, error) {
	s.release(ctx, command.OperationID)
	return &ReleaseResult{s.done()}, nil
}
