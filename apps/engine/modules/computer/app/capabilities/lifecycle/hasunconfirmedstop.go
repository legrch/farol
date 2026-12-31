package lifecycle

import (
	"context"
)

// HasUnconfirmedStop reports a standing Stop that nobody confirmed.
func (s *Capability) HasUnconfirmedStop(ctx context.Context) (bool, error) {
	now, err := s.Observe(ctx)
	if err != nil {
		return false, err
	}
	return now.Unconfirmed, nil
}
