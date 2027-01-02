package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// CreateAuthorized captures the final disclosure guard before admission. An
// exact replay keeps the original guard even when queueing failed.
func (s *Capability) CreateAuthorized(ctx context.Context, input conversation.Input, authorization capabilityport.SendAuthorization) (capabilityport.LiveConversation, error) {
	if authorization == nil {
		return nil, domain.ErrLifecycleInvalid
	}
	created, err := s.createConversation(ctx, input, authorization)
	if created == nil {
		return nil, err
	}
	return created, err
}
