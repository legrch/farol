package selection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Resolve matches the app's existing exact request semantics, including Effort.
// It cannot select another model, invent a default or adopt a newer snapshot.
// Service.Resolve separately performs the retained Client.Supports catalogue
// qualification and subsequent Recheck before publishing any resolved response.
func (a *SelectionAuthority) Resolve(ctx context.Context, req task.Selection) (task.Binding, error) {
	if err := a.usable(ctx); err != nil {
		return task.Binding{}, err
	}
	b := a.selected.Selection.Binding
	if req.Provider != b.Provider || req.ProjectID != b.ProjectID || req.WorkspaceID != b.WorkspaceID ||
		req.ModelAlias != b.ModelAlias || req.Effort != b.Effort {
		return task.Binding{}, domain.ErrIdentity
	}
	if err := a.Recheck(ctx, b); err != nil {
		return task.Binding{}, err
	}
	return b, nil
}
