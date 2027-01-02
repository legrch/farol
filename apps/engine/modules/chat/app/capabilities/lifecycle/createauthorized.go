package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// CreateAuthorized captures the final disclosure guard before admission. An
// exact replay keeps the original guard even when queueing failed.
func (s *Capability) CreateAuthorized(ctx context.Context, params capabilityport.CreateAuthorizedParams) (capabilityport.LiveConversation, error) {
	if params.Authorization == nil {
		return nil, domain.ErrLifecycleInvalid
	}
	created, err := s.createConversation(ctx, params.Input, params.Authorization)
	if created == nil {
		return nil, err
	}
	return created, err
}
