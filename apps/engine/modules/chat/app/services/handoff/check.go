package handoff

import (
	"context"

	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func (s *Service) check(ctx context.Context) error {
	if s == nil || s.store == nil || ctx == nil {
		return Invalid
	}
	if s.uncertain {
		return Unknown
	}
	if ctx.Err() != nil {
		return domainhandoff.Cancelled
	}
	return nil
}
