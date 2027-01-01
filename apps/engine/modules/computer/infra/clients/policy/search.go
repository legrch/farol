package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func (o *Client) Search(ctx context.Context, request client.SearchRequest) (*client.SearchResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Search(ctx, request)
}
