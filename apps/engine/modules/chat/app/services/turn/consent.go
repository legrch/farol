package turn

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// errAuthorizationInvalid refuses an approved admission that is malformed or that
// would leave a Send unchecked.
var errAuthorizationInvalid = errors.New("chat_account_authorization_invalid")

// approved is what an approved start carries into its admission.
type approved struct {
	account client.ApprovedAccount
	model   capability.CapturedModel
}

// guard is the check of every Send of one approved conversation. Without a
// captured model no Send would recheck it, and without a guard none would be
// checked at all, so neither admits anything.
func guard(consent capability.ConversationConsent, account approved, original turn.TurnBinding, selected string) (capability.SendAuthorization, error) {
	if account.model == nil || !original.Valid() {
		return nil, errAuthorizationInvalid
	}
	bound, err := consent.Bind(capability.BindConversationCommand{Account: &account.account, Original: original, Selected: selected, Model: account.model})
	if err != nil {
		return nil, err
	}
	if bound == nil {
		return nil, errAuthorizationInvalid
	}
	return bound.Authorize, nil
}
