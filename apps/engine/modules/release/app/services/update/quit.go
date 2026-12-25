package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// ApplyOnQuitCommand is one normal Quit and what the host answered about it
// before the command was made.
type ApplyOnQuitCommand struct {
	Request     rules.QuitRequest
	Eligibility rules.Eligibility
}
type ApplyOnQuitResult struct{ Receipt rules.Receipt }

func (s *Service) ApplyOnQuit(ctx context.Context, command ApplyOnQuitCommand) (*ApplyOnQuitResult, error) {
	completion, err := s.run(ctx, rules.Command{
		Kind: rules.ApplyOnQuit, Request: command.Request, Eligibility: command.Eligibility,
	})
	if err != nil {
		return nil, err
	}
	return &ApplyOnQuitResult{Receipt: completion.Receipt}, nil
}
