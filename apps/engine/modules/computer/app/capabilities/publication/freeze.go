package publication

import "context"

// Freeze joins in-flight publication and admission work on the effects
// gate, then closes the root permanently and withdraws the fence. Closure is
// permanent even when the withdrawal fails or the root is unknown; both, and
// an ended context, are refused. A repeated freeze withdraws again. No
// current-authority gate is held during storage IO or owner retirement.
func (s *Capability) Freeze(ctx context.Context) error {
	if ctx == nil {
		return s.unavailable()
	}
	s.effects.Lock()
	defer s.effects.Unlock()
	s.retiring = true
	_, err := s.withdraw()
	s.state.Lock()
	unknown := s.unknown
	s.state.Unlock()
	if err != nil || unknown || ctx.Err() != nil {
		return s.unavailable()
	}
	return nil
}
