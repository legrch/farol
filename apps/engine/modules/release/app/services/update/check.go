package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type CheckCommand struct{ Manual bool }

type CheckResult struct{}

func (s *Service) Check(ctx context.Context, command CheckCommand) (*CheckResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.Check, Manual: command.Manual}); err != nil {
		return nil, err
	}
	return &CheckResult{}, nil
}

type InitializeCommand struct{}

type InitializeResult struct{}

func (s *Service) Initialize(ctx context.Context, _ InitializeCommand) (*InitializeResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.Initialize}); err != nil {
		return nil, err
	}
	return &InitializeResult{}, nil
}

type ManualCheckCommand struct{}

type ManualCheckResult struct{}

// ManualCheck is the explicit check that then prepares a newly found build for
// an owner who opted in.
func (s *Service) ManualCheck(ctx context.Context, _ ManualCheckCommand) (*ManualCheckResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.ManualCheck}); err != nil {
		return nil, err
	}
	return &ManualCheckResult{}, nil
}

type ScheduledCheckCommand struct{}

type ScheduledCheckResult struct{}

// ScheduledCheck is the timer's tick; the service itself starts none.
func (s *Service) ScheduledCheck(ctx context.Context, _ ScheduledCheckCommand) (*ScheduledCheckResult, error) {
	if _, err := s.run(ctx, rules.Command{Kind: rules.ScheduledCheck}); err != nil {
		return nil, err
	}
	return &ScheduledCheckResult{}, nil
}
