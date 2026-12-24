// Package consent holds the account consent of a conversation: the explicit
// approval and the model captured under it guard every Send's final disclosure.
package consent

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

var (
	errAuthorizationInvalid = errors.New("chat_account_authorization_invalid")
	errAccountUnavailable   = errors.New("chat_account_unavailable")
	errSelectionCrossed     = errors.New("chat_account_selection_crossed")
	errConversationCrossed  = errors.New("chat_account_conversation_crossed")
)

// Capability is the consent mechanism of Chat. It holds only the account-scoped
// model policy: no conversation, grant or capture, so any number of
// conversations share one.
type Capability struct{ models client.BrowserModels }

// New serves captures from the given account-scoped model policy.
func New(models client.BrowserModels) *Capability { return &Capability{models: models} }

// Conversation uses the existing private explicit approval and Chat Send
// capability. It grants no Computer access and constructs no read intent. The
// trusted creator must capture it before authorized admission; declaring an
// account ID or observing a session cannot create the grant.
type Conversation struct {
	account  client.ApprovedAccount
	original turn.TurnBinding
	selected string
	model    *Model
}

// Bind copies the selected ID and original binding; later caller mutations
// cannot substitute another account or conversation. The private grant remains
// live and its owning service can revoke or replace it before either turn's
// Send. A command without a captured model skips the model recheck. Any other
// value than a capture this instance made, a nil pointer and another instance's
// capture included, is refused and never read as no model, and a nil Capability
// binds nothing.
func (c *Capability) Bind(cmd capability.BindConversationCommand) (capability.SendGuard, error) {
	if c == nil {
		return nil, errAuthorizationInvalid
	}
	var model *Model
	if cmd.Model != nil {
		captured, ok := cmd.Model.(*Model)
		if !ok || captured == nil || captured.owner != c {
			return nil, errAuthorizationInvalid
		}
		model = captured
	}
	account, original := cmd.Account, cmd.Original
	if account == nil || account.Grant == nil || !id.Valid(account.ApprovalID) || !id.Valid(cmd.Selected) || original.TaskEpoch == 0 || original.TurnGeneration == 0 {
		return nil, errAuthorizationInvalid
	}
	return &Conversation{account: *account, original: original, selected: cmd.Selected, model: model}, nil
}

// Authorize is the final Send guard. The Chat owner calls it once per physical
// Send, before disclosure.
func (c *Conversation) Authorize(ctx context.Context, current capability.SendCurrent) error {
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
	scope := client.AccountScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID}
	return c.account.Grant.WithCurrent(ctx, scope, c.account.ApprovalID, observed, func(approval client.AccountApproval) error {
		if approval.PrincipalKey != c.selected {
			return errSelectionCrossed
		}
		// Each explicit turn uses fresh VerifySend facts with the SAME approval
		// and immutable model mapping. A fresh observation never renews the grant.
		var checkModel func() error
		if c.model != nil {
			var err error
			checkModel, err = c.model.Dispatch(approval, observed)
			if err != nil {
				return err
			}
		}
		return current.WithCurrent(ctx, func(live turn.TurnBinding) error {
			if !sameConversation(b, live) {
				return errConversationCrossed
			}
			if checkModel != nil {
				return checkModel()
			}
			return nil
		})
	})
}

func sameConversation(original, live turn.TurnBinding) bool {
	if live == original {
		return true
	}
	// The same captured guard follows the original conversation. Only its exact
	// current capability supplies the successor turn; no receipt reconstructs it.
	// TurnID reuse at a newer generation is valid when it differs from the
	// immediate predecessor. The existing Follow owner enforces that comparison.
	return live.ProfileID == original.ProfileID && live.BackendGeneration == original.BackendGeneration && live.OwnerID == original.OwnerID && live.SessionID == original.SessionID && live.TaskID == original.TaskID && live.TaskEpoch == original.TaskEpoch && live.ParticipantID == original.ParticipantID && live.TurnGeneration > original.TurnGeneration && live.OperationID != original.OperationID
}
