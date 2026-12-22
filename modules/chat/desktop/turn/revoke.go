package turn

import (
	"context"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func (s *Ingress) serveRevoke(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatHandleRequest
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatHandleRequest", &in) != nil {
		return desktop.InvalidRequest()
	}
	return outcome("Empty", wire.Empty{}, s.revokeAccount(ctx, r.OperationID, in))
}

// Every successor handle keeps the same account owner. Revoking through an
// earlier turn therefore also fences the current turn's final disclosure.
func (s *Ingress) revokeAccount(ctx context.Context, operation string, in wire.ChatHandleRequest) error {
	if s == nil || ctx == nil || desktop.ValidateValue("ChatHandleRequest", in) != nil {
		return refusal("chat_account_revoke_invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.handles[in.HandleId]
	if !ok || h.account == nil {
		return refusal("chat_account_not_owned")
	}
	if !desktop.ValidID(operation) || s.revoked[h.account] || ctx.Err() != nil || s.used.Claim(operation) != nil {
		return refusal("chat_account_revoke_refused")
	}
	// Record this owner's one revoke attempt before withdrawal so a late or
	// unknown result is never replayed.
	s.revoked[h.account] = true
	revision, err := h.account.Revision(ctx)
	if err != nil {
		return err
	}
	if _, err = h.account.Revoke(ctx, revision); err != nil || ctx.Err() != nil {
		return errors.New("chat_account_revoke_unconfirmed")
	}
	return nil
}
