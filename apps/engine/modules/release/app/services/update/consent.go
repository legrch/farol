package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// The commands that record what the owner chose or saw.

type SetAutomaticCommand struct {
	Enabled bool
	Scope   rules.Scope
}
type SetAutomaticResult struct{ Preference rules.Preference }

func (s *Service) SetAutomatic(ctx context.Context, command SetAutomaticCommand) (*SetAutomaticResult, error) {
	completion, err := s.run(ctx, rules.Command{Kind: rules.SetAutomatic, Enabled: command.Enabled, Scope: command.Scope})
	if err != nil {
		return nil, err
	}
	return &SetAutomaticResult{Preference: completion.Written}, nil
}

type SetOnQuitCommand struct{ Enabled bool }
type SetOnQuitResult struct{ Preference rules.Preference }

func (s *Service) SetOnQuit(ctx context.Context, command SetOnQuitCommand) (*SetOnQuitResult, error) {
	completion, err := s.run(ctx, rules.Command{Kind: rules.SetOnQuit, Enabled: command.Enabled})
	if err != nil {
		return nil, err
	}
	return &SetOnQuitResult{Preference: completion.Written}, nil
}

type AcknowledgeCommand struct{ Key string }
type AcknowledgeResult struct{}

func (s *Service) Acknowledge(ctx context.Context, command AcknowledgeCommand) (*AcknowledgeResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.Acknowledge, Key: command.Key}); err != nil {
		return nil, err
	}
	return &AcknowledgeResult{}, nil
}
