package policy

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func (o *Client) Inspect(ctx context.Context, request clientport.ListRequest) (*clientport.DirectoryBinding, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Inspect(ctx, request)
}
