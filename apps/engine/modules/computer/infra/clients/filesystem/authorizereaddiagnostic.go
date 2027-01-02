package filesystem

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func (w *Client) AuthorizeReadDiagnostic(ctx context.Context, request clientport.ReadRequest) error {
	if err := cancelled(ctx); err != nil {
		return err
	}
	if request.Range != nil {
		return refusal("WORKSPACE_INVALID_REQUEST")
	}
	parts, err := components(request.RelativePath, false, false)
	if err != nil {
		return err
	}
	p, err := w.parsePolicy(request.Workspace)
	if err != nil {
		return err
	}
	if p.denies(parts) || !p.permitsFile(request.RelativePath) {
		return refusal("WORKSPACE_PATH_REFUSED")
	}
	return cancelled(ctx)
}
