package owner

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type ListQuery struct{}

// ListResult are the commands not proven to have ended; More were left out.
type ListResult struct {
	Commands []process.OwnedCommand
	More     bool
}

func (s *Service) List(_ context.Context, _ ListQuery) (*ListResult, error) {
	all, err := s.d.Commands.Owned()
	if err != nil {
		return nil, err
	}
	shown, more := process.OwnedCommands(all)
	return &ListResult{
		Commands: shown,
		More:     more,
	}, nil
}
