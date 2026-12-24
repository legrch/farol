package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// edit renames or pins, one of the two.
func edit(service *owner.Service) desktop.Method {
	return effect("TaskRegistryEdit", func(ctx context.Context, body wire.TaskRegistryEdit) (*desktop.Outcome, error) {
		if (body.Label == nil) == (body.Pinned == nil) {
			return desktop.InvalidRequest()
		}
		result, err := service.Edit(ctx, owner.EditCommand{ID: body.TaskId, TurnID: body.TurnId, Label: body.Label, Pinned: body.Pinned})
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}
