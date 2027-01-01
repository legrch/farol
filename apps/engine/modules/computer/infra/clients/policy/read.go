package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func (o *Client) Read(ctx context.Context, request client.ReadRequest) (*client.ReadResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Read(ctx, request)
}
