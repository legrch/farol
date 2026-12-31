package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Retention IO occurs outside the owner gate. The store must supply a
// publication at the same physical Chat root. Late/lost replies are fenced in
// both owners; no reload or compensating Retain can make the outcome known.
func (m *mutation) retainResult(ctx context.Context, result turn.Result, payload []byte, metadata conversation.Retained) error {
	s := m.handle.owner
	request := store.RetainRequest{Binding: m.handle.fixed, Result: result, Payload: append([]byte(nil), payload...), Conversation: metadata}
	receipt, err := s.deps.Results.Retain(ctx, request)
	s.deps.Gate.Lock()
	current := s.current(ctx, m)
	valid := err == nil && receipt != nil && receipt.Binding == request.Binding && receipt.Result == request.Result && receipt.Bytes == len(request.Payload) && receipt.Conversation == request.Conversation
	if valid {
		valid = receipt.Publication.Valid() && receipt.Publication.Root == s.root
	}
	if current != nil || !valid {
		s.unknown = true
		s.deps.Gate.Unlock()
		// This is the separate one-shot uncertainty marker, not a retry of
		// the original publication. Its failure never restores permission.
		_ = s.deps.Results.Fence(context.WithoutCancel(ctx))
		if current != nil {
			return current
		}
		return domainlifecycle.Unsettled
	}
	copy := *receipt
	m.retained = &copy
	s.deps.Gate.Unlock()
	return nil
}

// Called under the owner gate with the exact staged output, before terminal
// publication. It excludes prompts, frame history and reusable Send witnesses.
func retainedConversation(h *handle, state output.State) conversation.Retained {
	if h.conversation == nil {
		return conversation.Retained{}
	}
	return conversation.Retained{
		ProviderConversationID: h.conversation.providerID,
		ProviderUserTurnID:     state.UserID, ProviderReplyID: state.ReplyID,
		Requested: h.target.Selection, Observed: h.verification.Observed.Projection(),
		Evidence: h.verification.Evidence(h.target.Selection, h.target.Resolution), Complete: state.Complete,
	}
}
