package filesystem

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// GitMetadata reads Git the same way under either file policy.
func (w *Client) GitMetadata(ctx context.Context, params clientport.GitMetadataParams) (*authority.GitMetadata, error) {
	measured := params.Measured
	historyApproved := params.HistoryApproved

	return GitMetadata(ctx, measured, historyApproved)
}
