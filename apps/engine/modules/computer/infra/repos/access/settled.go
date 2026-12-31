package access

import (
	"context"
)

// SettleInheritedStop releases the original Stop an earlier lifetime of this
// store left unfinished, and reports whether one still restricts. proven is the
// caller's word that a fresh start found no member and no shell command of that
// lifetime left. Nothing is written and nothing of the Stop is acknowledged or
// repeated: the next lifetime reads the same entry and asks again.
func (s *Store) SettleInheritedStop(ctx context.Context, proven bool) (held bool, err error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return false, err
	}
	if proven && s.inheritedStopID != "" {
		s.stops.Released = s.inheritedStopID
	}
	return s.stops.Pending(), nil
}
