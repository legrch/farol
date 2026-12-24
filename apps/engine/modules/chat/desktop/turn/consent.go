package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/transport/desktop"
)

var errAccountUnavailable = errors.New("chat_account_unavailable")

// errAuthorizationInvalid refuses an account authorization that is malformed or
// that would leave a Send unchecked.
var errAuthorizationInvalid = errors.New("chat_account_authorization_invalid")

// authorization captures the account consent of a new conversation as the Send
// guard of the Chat contract. The identifiers and the binding must already have
// their wire form; the consent itself belongs to the application.
func authorization(consent capability.ConversationConsent, account *client.ApprovedAccount, original conversation.Binding, selectedAccount string, model capability.CapturedModel) (conversation.SendAuthorization, error) {
	if account == nil || !desktop.ValidID(account.ApprovalID) || !desktop.ValidID(selectedAccount) || desktop.ValidateValue("ChatTurnBinding", wireBinding(original)) != nil {
		return nil, errAuthorizationInvalid
	}
	captured, err := consent.Bind(capability.BindConversationCommand{Account: account, Original: turnBinding(original), Selected: selectedAccount, Model: model})
	if err != nil {
		return nil, err
	}
	// Admitting without a guard would leave the conversation's Send unchecked.
	if captured == nil {
		return nil, errAuthorizationInvalid
	}
	return func(ctx context.Context, current *conversation.SendCurrent) error {
		if current == nil {
			return captured.Authorize(ctx, nil)
		}
		return captured.Authorize(ctx, sendCurrent{current})
	}, nil
}

// sendCurrent presents the contract capability of one dispatch as the
// application port. It adds no authority and keeps the contract's expiry.
type sendCurrent struct{ live *conversation.SendCurrent }

func (c sendCurrent) AccountSnapshot(ctx context.Context) (approval.AccountObservation, error) {
	v, err := c.live.AccountSnapshot(ctx)
	if err != nil || v == nil {
		return approval.AccountObservation{}, errAccountUnavailable
	}
	return approval.AccountObservation{State: v.State, Source: v.Source, PrincipalKey: v.PrincipalKey, ObservedAtMillis: v.ObservedAtMillis, ExpiresAtMillis: v.ExpiresAtMillis}, nil
}

// A missing live binding reaches the guard as the zero binding, which crosses
// every captured conversation.
func (c sendCurrent) WithCurrent(ctx context.Context, inspect func(turn.TurnBinding) error) error {
	return c.live.WithCurrent(ctx, func(live *conversation.Binding) error {
		if live == nil {
			return inspect(turn.TurnBinding{})
		}
		return inspect(turnBinding(*live))
	})
}

func turnBinding(b conversation.Binding) turn.TurnBinding {
	return turn.TurnBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
}
