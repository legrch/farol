package owner

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ListProcessesResult are the commands not proven to have ended; More were left out.
type ListProcessesResult struct {
	Commands []process.OwnedCommand
	More     bool
}

func (s *Service) ListProcesses(_ context.Context) (*ListProcessesResult, error) {
	all, err := s.d.Commands.Owned()
	if err != nil {
		return nil, err
	}
	shown, more := process.OwnedCommands(all)
	return &ListProcessesResult{
		Commands: shown,
		More:     more,
	}, nil
}
