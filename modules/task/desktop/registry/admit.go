package registry

import (
	"context"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	owner "github.com/legrch/farol/modules/task/app/services/registry"
	"github.com/legrch/farol/modules/task/domain/registry"
	"github.com/legrch/farol/transport/desktop"
)

func admit(service *owner.Service) desktop.Method {
	return effect("TaskRegistryAdmit", func(ctx context.Context, body wire.TaskRegistryAdmit) (*desktop.Outcome, error) {
		cmd := owner.AdmitCommand{Origin: owner.Origin(body.Origin)}
		if (cmd.Origin == owner.FromThread) != (body.ThreadId != nil) {
			return desktop.InvalidRequest()
		}
		if body.ThreadId != nil {
			cmd.Thread = *body.ThreadId
		}
		result, err := service.Admit(ctx, cmd)
		// The one value a thread's admission takes from outside is its identity,
		// and a refused one has this word today.
		if cmd.Origin == owner.FromThread && errors.Is(err, registry.ErrValue) {
			return &desktop.Outcome{Status: "refused", Code: "TASK_IDENTITY_INVALID"}, nil
		}
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}
