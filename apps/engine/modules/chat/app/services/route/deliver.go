package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type DeliverCommand struct {
	Turn turn.ID
	// Answer marks answer text that is not empty.
	Answer bool
}

type DeliverResult struct{}

// Deliver records that accepted output reached the host. Output with no open
// response breaks the stream.
func (s *Service) Deliver(_ context.Context, cmd DeliverCommand) (*DeliverResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	var next turn.Route
	var code turn.Code
	if kept := s.turns[cmd.Turn]; kept != nil && kept.round == 0 {
		next, code = s.route.Break(cmd.Turn)
	} else {
		next, code = s.route.Deliver(cmd.Turn, cmd.Answer)
	}
	s.route = next
	if code != "" {
		return nil, code
	}
	return &DeliverResult{}, nil
}

type BreakCommand struct{ Turn turn.ID }

type BreakResult struct{}

// Break records that the page's stream did not continue what was delivered.
func (s *Service) Break(_ context.Context, cmd BreakCommand) (*BreakResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	next, _ := s.route.Break(cmd.Turn)
	s.route = next
	return &BreakResult{}, nil
}
