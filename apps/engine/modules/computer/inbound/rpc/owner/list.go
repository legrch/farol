package owner

import (
	"context"
	"strconv"

	ownersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/owner"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var listing = invocation.Call[wire.Empty, *computerv1.OwnedCommands]{Response: "ComputerOwnedCommands"}

func (s *Server) List(ctx context.Context, _ *computerv1.OwnedCommandsRequest) (*computerv1.OwnedCommands, error) {
	result, err := s.processes.List(ctx, ownersvc.ListQuery{})
	if err != nil {
		return nil, err
	}
	out := &computerv1.OwnedCommands{More: result.More}
	for _, cmd := range result.Commands {
		out.Commands = append(out.Commands, &computerv1.OwnedCommand{
			CommandId: cmd.OperationID,
			Client:    optional(cmd.Client.Stored()),
			Text:      optional(cmd.Text),
			Folder:    optional(cmd.Folder),
			StartedAt: strconv.FormatInt(cmd.StartedAt, 10),
			State:     string(cmd.State),
			CanStop:   cmd.CanStop,
		})
	}
	return out, nil
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
