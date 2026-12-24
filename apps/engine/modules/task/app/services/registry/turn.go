package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// The turns of a task's page. The epoch is the caller's: this service only
// compares and stores it.

type BeginCommand struct {
	ID, TurnID string
	Epoch      uint64
}

type BeginResult struct{ Change }

// Begin marks the task running under the lease, before anything can submit the
// turn.
func (s *Service) Begin(ctx context.Context, cmd BeginCommand) (*BeginResult, error) {
	next, err := s.apply(ctx, change{leased: true, transition: of(cmd.ID, cmd.TurnID, func(r registry.Registry) (registry.Registry, error) {
		return r.Open(cmd.ID, cmd.Epoch)
	})})
	if err != nil {
		return nil, err
	}
	return &BeginResult{changed(next, cmd.ID)}, nil
}

type LaunchCommand struct {
	ID, TurnID string
	Epoch      uint64
}

type LaunchResult struct{ Change }

// Launch puts the admitted turn in flight. It is part of starting a turn, so a
// drained service refuses it too.
func (s *Service) Launch(ctx context.Context, cmd LaunchCommand) (*LaunchResult, error) {
	next, err := s.apply(ctx, change{transition: of(cmd.ID, cmd.TurnID, func(r registry.Registry) (registry.Registry, error) {
		return r.Launch(cmd.ID, cmd.Epoch)
	})})
	if err != nil {
		return nil, err
	}
	return &LaunchResult{changed(next, cmd.ID)}, nil
}

type SettleCommand struct {
	ID, TurnID string
	Epoch      uint64
	Result     registry.TurnResult
}

type SettleResult struct{ Change }

// Settle ends the turn at an epoch.
func (s *Service) Settle(ctx context.Context, cmd SettleCommand) (*SettleResult, error) {
	next, err := s.apply(ctx, change{drained: true, transition: of(cmd.ID, cmd.TurnID, func(r registry.Registry) (registry.Registry, error) {
		return r.Settle(cmd.ID, cmd.Epoch, cmd.Result)
	})})
	if err != nil {
		return nil, err
	}
	return &SettleResult{changed(next, cmd.ID)}, nil
}
