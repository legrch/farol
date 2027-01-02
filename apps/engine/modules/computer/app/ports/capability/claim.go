package capability

import "context"

// Claims spends operation IDs across all writers of one root.
type Claims interface {
	Claim(ctx context.Context, operationID string) error
}
