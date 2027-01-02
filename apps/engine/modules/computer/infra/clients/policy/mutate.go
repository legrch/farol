package policy

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func (o *Client) Mutate(ctx context.Context, request clientport.MutationRequest) (*mutation.Receipt, error) {
	selected, err := o.writer(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Mutate(ctx, request)
}
