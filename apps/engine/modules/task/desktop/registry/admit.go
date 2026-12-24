package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func admit(service *owner.Service) desktop.Method {
	return effect("TaskRegistryAdmit", func(ctx context.Context, body wire.TaskRegistryAdmit) (*desktop.Outcome, error) {
		cmd := owner.AdmitCommand{Origin: owner.Origin(body.Origin)}
		thread := cmd.Origin == owner.FromThread
		if thread != (body.ThreadId != nil) || thread != (body.Epoch != nil) {
			return desktop.InvalidRequest()
		}
		if thread {
			cmd.Thread, cmd.Epoch = *body.ThreadId, desktop.Uint(*body.Epoch)
		}
		result, err := service.Admit(ctx, cmd)
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}
