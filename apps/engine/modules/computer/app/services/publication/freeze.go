package publication

import "context"

// FreezeCommand closes publication and admission for retirement.
type FreezeCommand struct{}

// FreezeResult reports a clean freeze.
type FreezeResult struct{}

// Freeze joins in-flight publication and admission work on the effects
// gate, then closes the root permanently and withdraws the fence. Closure is
// permanent even when the withdrawal fails or the root is unknown; both, and
// an ended context, are refused. A repeated freeze withdraws again. No
// current-authority gate is held during storage IO or owner retirement.
func (s *Service) Freeze(ctx context.Context, _ FreezeCommand) (*FreezeResult, error) {
	if ctx == nil {
		return nil, s.unavailable()
	}
	s.effects.Lock()
	defer s.effects.Unlock()
	s.retiring = true
	_, err := s.withdraw()
	s.state.Lock()
	unknown := s.unknown
	s.state.Unlock()
	if err != nil || unknown || ctx.Err() != nil {
		return nil, s.unavailable()
	}
	return &FreezeResult{}, nil
}
