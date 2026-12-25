package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// judge is task.registry.steps: what the desktop does for a command, or why it
// does nothing. It changes nothing, so it needs no operation identity.
func judge(service *owner.Service) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.TaskRegistryCommand
		if !envelope.DecodeRead(r, "TaskRegistryCommand", &body) {
			return envelope.InvalidRequest()
		}
		result, err := service.Steps(ctx, owner.StepsQuery{Command: command(body)})
		if err != nil {
			return refusal(err)
		}
		steps := make([]string, len(result.Steps))
		for i, step := range result.Steps {
			steps[i] = string(step)
		}
		return envelope.ShapedResult("TaskRegistrySteps", wire.TaskRegistrySteps{Steps: steps}, nil)
	}}
}

func command(body wire.TaskRegistryCommand) registry.Command {
	is := func(fact *bool) bool { return fact != nil && *fact }
	result := registry.Command{
		Verb: registry.Verb(body.Command), Closed: is(body.Closed), Demo: is(body.Demo), Pending: is(body.Pending),
		Writable: is(body.Writable), Busy: is(body.Busy), Ready: is(body.Ready), Page: is(body.Page), Route: is(body.Route),
		Closing: is(body.Closing), Surface: is(body.Surface), Turn: registry.TurnNone,
	}
	if body.Task != nil {
		result.Task = *body.Task
	}
	if body.Turn != nil {
		result.Turn = registry.Turning(*body.Turn)
	}
	return result
}
