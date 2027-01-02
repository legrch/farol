package settings

import "context"

// Watch answers the shown state as soon as it is later than after. It answers the current one when the caller's time ends or the owner
// stops watching.
func (s *Capability) Watch(ctx context.Context, after uint64) *Awaited {
	for {
		s.mu.Lock()
		shown, changed, quiet := s.shown(), s.changed, s.quiet
		s.mu.Unlock()
		if quiet || shown.Sequence > after || ctx.Err() != nil {
			return &Awaited{
				Shown: *shown,
				Quiet: quiet,
			}
		}
		select {
		case <-changed:
		case <-ctx.Done():
		}
	}
}
