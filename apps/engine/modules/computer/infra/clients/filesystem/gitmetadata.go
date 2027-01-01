package filesystem

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// GitMetadata reads Git the same way under either file policy.
func (w *Client) GitMetadata(ctx context.Context, measured workspace.Root, historyApproved bool) (*authority.GitMetadata, error) {
	return GitMetadata(ctx, measured, historyApproved)
}
