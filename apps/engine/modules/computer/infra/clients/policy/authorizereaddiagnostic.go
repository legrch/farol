package policy

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func (o *Client) AuthorizeReadDiagnostic(ctx context.Context, request clientport.ReadRequest) error {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return err
	}
	return selected.AuthorizeReadDiagnostic(ctx, request)
}
