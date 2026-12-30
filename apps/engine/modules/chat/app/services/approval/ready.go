package approval

import (
	"context"

	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

func (s *Service) ready(ctx context.Context) error {
	if s == nil || s.gate == nil || s.clock == nil || s.usedIDs == nil || ctx == nil {
		return domainapproval.Invalid
	}
	if ctx.Err() != nil {
		return domainapproval.Cancelled
	}
	return nil
}
