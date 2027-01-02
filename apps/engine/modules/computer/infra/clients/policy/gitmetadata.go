package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
)

// GitMetadata reads Git the same way under either file policy.
func (o *Client) GitMetadata(ctx context.Context, measured workspace.Root, historyApproved bool) (*authority.GitMetadata, error) {
	return filesystemclient.GitMetadata(ctx, measured, historyApproved)
}
