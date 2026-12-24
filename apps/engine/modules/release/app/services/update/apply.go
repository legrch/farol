package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// The commands that hand off to the helper.

type RestartCommand struct{}
type RestartResult struct{}

func (s *Service) Restart(ctx context.Context, _ RestartCommand) (*RestartResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.Restart}); err != nil {
		return nil, err
	}
	return &RestartResult{}, nil
}

// ConfirmRestartCommand names the version whose browser interruption the owner
// confirmed.
type ConfirmRestartCommand struct{ Version string }
type ConfirmRestartResult struct{}

func (s *Service) ConfirmRestart(ctx context.Context, command ConfirmRestartCommand) (*ConfirmRestartResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.ConfirmRestart, Version: command.Version}); err != nil {
		return nil, err
	}
	return &ConfirmRestartResult{}, nil
}

type RestoreCommand struct{ Action rules.Action }
type RestoreResult struct{}

func (s *Service) Restore(ctx context.Context, command RestoreCommand) (*RestoreResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.Restore, Action: command.Action}); err != nil {
		return nil, err
	}
	return &RestoreResult{}, nil
}
