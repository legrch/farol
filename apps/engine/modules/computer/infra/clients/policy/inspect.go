package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func (o *Client) Inspect(ctx context.Context, request client.ListRequest) (*client.DirectoryBinding, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Inspect(ctx, request)
}
