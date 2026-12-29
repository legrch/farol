package publication

import "context"

// HoldEffectsCommand runs one effect under the effects gate.
type HoldEffectsCommand struct {
	Run func() error
}

// HoldEffectsResult reports the effect's success.
type HoldEffectsResult struct{}

// HoldEffects serializes Run with publication, admission, renewal,
// retirement and continuity IO, and returns its error unchanged.
func (s *Service) HoldEffects(_ context.Context, cmd HoldEffectsCommand) (*HoldEffectsResult, error) {
	if cmd.Run == nil {
		return nil, s.unavailable()
	}
	s.effects.Lock()
	defer s.effects.Unlock()
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return &HoldEffectsResult{}, nil
}
