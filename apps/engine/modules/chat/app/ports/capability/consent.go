// Package capability declares what Chat's scenarios ask of a mechanism of the
// same application layer. A scenario names these interfaces; composition alone
// builds the implementation.
package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ModelConsent is what the start of a conversation asks of consent. A start
// without it fails at the capture with chat_model_capture_invalid and admits
// nothing.
type ModelConsent interface {
	// Capture records the account-scoped model before admission. A failure
	// returns no capture, never an empty one; the start admits nothing on an
	// answer with neither a capture nor an error.
	Capture(context.Context, CaptureModelCommand) (CapturedModel, error)
}

// ConversationConsent is what the conversation adapter asks of consent. The
// adapter is not constructed without it.
type ConversationConsent interface {
	// Bind builds the Send guard of one conversation. The guard keeps the grant
	// itself, so revoking or replacing the approval still refuses a later Send.
	// The adapter refuses an answer with neither a guard nor an error.
	Bind(BindConversationCommand) (SendGuard, error)
}

// SendGuard is the final Send guard of one conversation. The Chat owner calls it
// once per physical Send, before disclosure.
type SendGuard interface {
	Authorize(context.Context, SendCurrent) error
}

// CapturedModel is the model captured under one approval. It is opaque: a
// consumer only carries it from Capture to Bind, so it declares no method. Bind
// accepts only a capture made by the same instance that binds it. To Bind, no
// value at all means that there is no model to recheck; the adapter's admission
// of an approved account refuses that.
type CapturedModel interface{}

// CaptureModelCommand is one capture under the account's retained grant.
type CaptureModelCommand struct {
	Account     *client.ApprovedAccount
	Capture     client.ModelSelectionCapture
	Scope       client.AccountScope
	Observation approval.AccountObservation
	Clock       client.AccountClock
}

// BindConversationCommand names the conversation a guard belongs to.
type BindConversationCommand struct {
	Account  *client.ApprovedAccount
	Original turn.TurnBinding
	Selected string
	Model    CapturedModel
}
