package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var judging = invocation.Call[wire.TaskRegistryCommand, *taskv1.RegistrySteps]{
	Request: "TaskRegistryCommand", Response: "TaskRegistrySteps", Ended: ended[wire.TaskRegistryCommand],
	Result: func(out *taskv1.RegistrySteps) (any, error) {
		// No step is an empty list on the wire, not an absent one.
		return wire.TaskRegistrySteps{Steps: append([]string{}, out.GetSteps()...)}, nil
	},
}

// Steps says what the desktop does for a command, or why it does nothing. It
// changes nothing, so it needs no operation identity.
func (s *Server) Steps(ctx context.Context, in *taskv1.RegistryCommand) (*taskv1.RegistrySteps, error) {
	result, err := s.tasks.Steps(ctx, owner.StepsQuery{Command: command(in)})
	if err != nil {
		return nil, err
	}
	out := &taskv1.RegistrySteps{}
	for _, step := range result.Steps {
		out.Steps = append(out.Steps, string(step))
	}
	return out, nil
}

// command reads a fact that the desktop does not send as not there.
func command(in *taskv1.RegistryCommand) registry.Command {
	return registry.Command{
		Verb: registry.Verb(in.GetCommand()), Task: in.GetTask(), Closed: in.GetClosed(), Demo: in.GetDemo(),
		Pending: in.GetPending(), Writable: in.GetWritable(), Busy: in.GetBusy(), Ready: in.GetReady(),
		Page: in.GetPage(), Route: in.GetRoute(),
	}
}
