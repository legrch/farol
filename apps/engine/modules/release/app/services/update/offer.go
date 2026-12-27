package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// The commands that act on what is offered.

type DownloadCommand struct{ Offer string }
type DownloadResult struct{}

func (s *Service) Download(ctx context.Context, choice DownloadCommand) (*DownloadResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.Download, Offer: choice.Offer}); err != nil {
		return nil, err
	}
	return &DownloadResult{}, nil
}

type SkipCommand struct{ Offer string }
type SkipResult struct{}

func (s *Service) Skip(ctx context.Context, choice SkipCommand) (*SkipResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.Skip, Offer: choice.Offer}); err != nil {
		return nil, err
	}
	return &SkipResult{}, nil
}

type LaterCommand struct{ Offer string }
type LaterResult struct{}

func (s *Service) Later(ctx context.Context, choice LaterCommand) (*LaterResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.Later, Offer: choice.Offer}); err != nil {
		return nil, err
	}
	return &LaterResult{}, nil
}

// PrepareLocalCommand imports the archive the composition selected. Replacing
// needs the exact admitted build.
type PrepareLocalCommand struct {
	Replacing bool
	BuildID   string
}
type PrepareLocalResult struct{}

func (s *Service) PrepareLocal(ctx context.Context, command PrepareLocalCommand) (*PrepareLocalResult, error) {
	request := rules.Command{Kind: rules.PrepareLocal, Replacing: command.Replacing, BuildID: command.BuildID}
	if _, err := s.run(ctx, request); err != nil {
		return nil, err
	}
	return &PrepareLocalResult{}, nil
}
