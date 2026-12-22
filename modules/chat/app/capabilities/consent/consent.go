// Package consent holds the account consent of one conversation: the explicit
// approval and the model captured under it guard every Send's final disclosure.
package consent

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/pkg/kernel/domain/id"
)

// Conversation uses the existing private explicit approval and Chat Send
// capability. It grants no Computer access and constructs no read intent. The
// trusted creator must capture it before authorized admission; declaring an
// account ID or observing a session cannot create the grant.
type Conversation struct {
	account  port.ApprovedAccount
	original port.TurnBinding
	selected string
	model    *Model
}

// New copies the selected ID and original binding; later caller mutations cannot
// substitute another account or conversation. The private grant remains live and
// its owning service can revoke or replace it before either turn's Send. A nil
// model skips the model recheck.
func New(account *port.ApprovedAccount, original port.TurnBinding, selected string, model *Model) (*Conversation, error) {
	if account == nil || account.Grant == nil || !id.Valid(account.ApprovalID) || !id.Valid(selected) || original.TaskEpoch == 0 || original.TurnGeneration == 0 {
		return nil, errors.New("chat_account_authorization_invalid")
	}
	return &Conversation{account: *account, original: original, selected: selected, model: model}, nil
}

// Authorize is the final Send guard. The Chat owner calls it once per physical
// Send, before disclosure.
func (c *Conversation) Authorize(ctx context.Context, current port.SendCurrent) error {
	if c == nil || ctx == nil || current == nil || c.account.Grant == nil {
		return errors.New("chat_account_authorization_invalid")
	}
	// A detached snapshot is evidence only. Read it before taking the account
	// gate, then enter account -> exact Chat dispatch without network or host IO.
	observed, err := current.AccountSnapshot(ctx)
	if err != nil {
		return errors.New("chat_account_unavailable")
	}
	b := c.original
	scope := port.AccountScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID}
	return c.account.Grant.WithCurrent(ctx, scope, c.account.ApprovalID, observed, func(approval port.AccountApproval) error {
		if approval.PrincipalKey != c.selected {
			return errors.New("chat_account_selection_crossed")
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
		return current.WithCurrent(ctx, func(live port.TurnBinding) error {
			if !sameConversation(b, live) {
				return errors.New("chat_account_conversation_crossed")
			}
			if checkModel != nil {
				return checkModel()
			}
			return nil
		})
	})
}

func sameConversation(original, live port.TurnBinding) bool {
	if live == original {
		return true
	}
	// The same captured guard follows the original conversation. Only its exact
	// current capability supplies the successor turn; no receipt reconstructs it.
	// TurnID reuse at a newer generation is valid when it differs from the
	// immediate predecessor. The existing Follow owner enforces that comparison.
	return live.ProfileID == original.ProfileID && live.BackendGeneration == original.BackendGeneration && live.OwnerID == original.OwnerID && live.SessionID == original.SessionID && live.TaskID == original.TaskID && live.TaskEpoch == original.TaskEpoch && live.ParticipantID == original.ParticipantID && live.TurnGeneration > original.TurnGeneration && live.OperationID != original.OperationID
}
