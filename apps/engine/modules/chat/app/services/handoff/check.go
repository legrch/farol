package handoff

import (
	"context"
)

func (s *Service) check(ctx context.Context) error {
	if s == nil || s.store == nil || ctx == nil {
		return Invalid
	}
	if s.uncertain {
		return Unknown
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	return nil
}
