package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var judging = invocation.Call[wire.TaskRegistryCommand, *chatv1.RegistrySteps]{
	Request: "TaskRegistryCommand", Response: "TaskRegistrySteps", Ended: ended[wire.TaskRegistryCommand],
}

// Steps says what the desktop does for a command, or why it does nothing. It
// changes nothing, so it needs no operation identity.
func (s *Server) Steps(ctx context.Context, in *chatv1.RegistryCommand) (*chatv1.RegistrySteps, error) {
	result, err := s.tasks.Steps(ctx, owner.StepsQuery{Command: command(in)})
	if err != nil {
		return nil, err
	}
	out := &chatv1.RegistrySteps{}
	for _, step := range result.Steps {
		out.Steps = append(out.Steps, string(step))
	}
	return out, nil
}

// command reads a fact that the desktop does not send as not there.
func command(in *chatv1.RegistryCommand) conversation.Command {
	return conversation.Command{
		Verb: conversation.Verb(in.GetCommand()), Task: in.GetTask(), Closed: in.GetClosed(), Demo: in.GetDemo(),
		Pending: in.GetPending(), Writable: in.GetWritable(), Busy: in.GetBusy(), Ready: in.GetReady(),
		Page: in.GetPage(), Route: in.GetRoute(),
	}
}
