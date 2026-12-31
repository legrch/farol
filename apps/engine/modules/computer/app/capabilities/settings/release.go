package settings

import "context"

// Release ends the hold of one admitted edit: it is the writer's hold ending after the effect's outcome; a repeated
// release, or one without a hold, does nothing. It waits for no turn: the
// caller of a completed edit is waiting, and a change under way may take long.
func (s *Capability) Release(ctx context.Context, operationID string) Outcome {
	s.release(ctx, operationID)
	return s.done()
}
