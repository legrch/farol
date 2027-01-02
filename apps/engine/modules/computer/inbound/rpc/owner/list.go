package owner

import (
	"context"
	"strconv"

	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var listing = invocation.Call[wire.Empty, *computer.OwnedCommands]{Response: "ComputerOwnedCommands"}

func (s *Server) List(ctx context.Context, _ *computer.OwnedCommandsRequest) (*computer.OwnedCommands, error) {
	result, err := s.processes.ListProcesses(ctx)
	if err != nil {
		return nil, err
	}
	out := &computer.OwnedCommands{More: result.More}
	for _, cmd := range result.Commands {
		out.Commands = append(out.Commands, &computer.OwnedCommand{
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
