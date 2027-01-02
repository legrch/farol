package filesystem

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

func (w *Client) AuthorizeReadDiagnostic(ctx context.Context, request clientport.ReadParams) error {
	if err := walk.Cancelled(ctx); err != nil {
		return err
	}
	if request.Range != nil {
		return walk.Refusal("WORKSPACE_INVALID_REQUEST")
	}
	parts, err := walk.Components(request.RelativePath, false, false)
	if err != nil {
		return err
	}
	p, err := w.parsePolicy(request.Workspace)
	if err != nil {
		return err
	}
	if p.Denies(parts) || !p.PermitsFile(request.RelativePath) {
		return walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	return walk.Cancelled(ctx)
}
