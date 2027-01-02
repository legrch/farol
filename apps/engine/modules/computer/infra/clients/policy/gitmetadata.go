package policy

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
)

// GitMetadata reads Git the same way under either file policy.
func (o *Client) GitMetadata(ctx context.Context, params clientport.GitMetadataParams) (*authority.GitMetadata, error) {
	measured := params.Measured
	historyApproved := params.HistoryApproved

	return filesystemclient.GitMetadata(ctx, measured, historyApproved)
}
