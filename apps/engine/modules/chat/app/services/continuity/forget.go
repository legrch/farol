package continuity

import "context"

// ForgetCommand names a task that is gone.
type ForgetCommand struct{ TaskID string }

// ForgetResult is empty.
type ForgetResult struct{}

// Forget removes the context of a task that is gone, whether or not the recovery
// read the store. Before the recovery concluded, its fences wait for that.
func (r *Service) Forget(ctx context.Context, cmd ForgetCommand) (*ForgetResult, error) {
	if r == nil {
		return nil, errNoStore
	}
	select {
	case r.turn <- struct{}{}:
		defer func() { <-r.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if _, err := r.contexts.Delete(ctx, DeleteCommand{TaskID: cmd.TaskID, ModelID: storedModel}); err != nil {
		return nil, err
	}
	return &ForgetResult{}, nil
}
