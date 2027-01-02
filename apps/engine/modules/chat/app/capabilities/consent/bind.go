package consent

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/opaque"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Bind copies the selected ID and original binding; later caller mutations
// cannot substitute another account or conversation. The private grant remains
// live and its owning service can revoke or replace it before either turn's
// Send. A command without a captured model skips the model recheck. Any other
// value than a capture this instance made, a nil pointer and another instance's
// capture included, is refused and never read as no model, and a nil Capability
// binds nothing.
func (c *Capability) Bind(cmd capabilityport.BindParams) (capabilityport.SendGuard, error) {
	if c == nil {
		return nil, errAuthorizationInvalid
	}
	var model *capturedModel
	if cmd.Model != nil {
		captured, ok := cmd.Model.(*capturedModel)
		if !ok || captured == nil || captured.owner != c {
			return nil, errAuthorizationInvalid
		}
		model = captured
	}
	principal, original := cmd.Account, cmd.Original
	if principal == nil || principal.Grant == nil || !opaque.Valid(principal.ApprovalID) || !opaque.Valid(cmd.Selected) || original.TaskEpoch == 0 || original.TurnGeneration == 0 {
		return nil, errAuthorizationInvalid
	}
	return &sendGuard{
		account:  *principal,
		original: original,
		selected: cmd.Selected,
		model:    model,
	}, nil
}

var (
	errAuthorizationInvalid = errors.New("chat_account_authorization_invalid")
	errAccountUnavailable   = errors.New("chat_account_unavailable")
	errSelectionCrossed     = errors.New("chat_account_selection_crossed")
	errConversationCrossed  = errors.New("chat_account_conversation_crossed")
)

// sendGuard uses the existing private explicit approval and Chat Send
// capability. It grants no Computer access and constructs no read intent. The
// trusted creator must capture it before authorized admission; declaring an
// account ID or observing a session cannot create the grant.
type sendGuard struct {
	account  capabilityport.ApprovedAccount
	original turn.TurnBinding
	selected string
	model    *capturedModel
}

// Authorize is the final Send guard. The Chat owner calls it once per physical
// Send, before disclosure.
func (c *sendGuard) Authorize(ctx context.Context, current capabilityport.SendCurrent) error {
	if c == nil || ctx == nil || current == nil || c.account.Grant == nil {
		return errAuthorizationInvalid
	}
	// A detached snapshot is evidence only. Read it before taking the account
	// gate, then enter account -> exact Chat dispatch without network or host IO.
	observed, err := current.AccountSnapshot(ctx)
	if err != nil {
		return errAccountUnavailable
	}
	b := c.original
	scope := conversation.AccountScope(b)
	return c.account.Grant.WithCurrent(ctx, capabilityport.WithCurrentParams{
		Scope:       scope,
		ApprovalID:  c.account.ApprovalID,
		Observation: observed,
	}, func(approval account.Approval) error {
		if approval.PrincipalKey != c.selected {
			return errSelectionCrossed
		}
		// Each explicit turn uses fresh VerifySend facts with the SAME approval
		// and immutable model mapping. A fresh observation never renews the grant.
		var checkModel func() error
		if c.model != nil {
			var err error
			checkModel, err = c.model.Dispatch(DispatchParams{
				Approval:    approval,
				Observation: observed,
			})
			if err != nil {
				return err
			}
		}
		return current.WithCurrent(ctx, func(live turn.TurnBinding) error {
			if live != b && !conversation.Succeeds(b, live) {
				return errConversationCrossed
			}
			if checkModel != nil {
				return checkModel()
			}
			return nil
		})
	})
}
