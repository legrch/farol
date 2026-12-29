package publication

import "context"

// PoisonCommand marks the root unknown.
type PoisonCommand struct{}

// PoisonResult reports the poison.
type PoisonResult struct{}

// Poison withdraws the fence before any separate storage or Chat cleanup,
// then marks the root unknown. Unknown never permits a replay, a
// replacement route or a fresh journal in another root.
func (s *Service) Poison(_ context.Context, _ PoisonCommand) (*PoisonResult, error) {
	s.poison()
	return &PoisonResult{}, nil
}

func (s *Service) poison() {
	_, _ = s.withdraw()
	s.state.Lock()
	s.unknown = true
	s.state.Unlock()
}
