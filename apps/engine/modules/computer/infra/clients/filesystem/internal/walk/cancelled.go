package walk

import "context"

// Cancelled refuses once the request has ended.
func Cancelled(ctx context.Context) error {
	if ctx.Err() != nil {
		return Refusal("WORKSPACE_REQUEST_CANCELLED")
	}
	return nil
}
