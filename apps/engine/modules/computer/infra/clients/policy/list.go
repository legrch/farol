package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func (o *Client) List(ctx context.Context, request client.ListRequest) (*client.ListResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.List(ctx, request)
}
