// Package capability declares what Chat's scenarios ask of a mechanism of the
// same application layer. A scenario names these interfaces; composition alone
// builds the implementation.
package capability

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/port"
)

// ModelConsent is what the start of a conversation asks of consent.
type ModelConsent interface {
	// Capture records the account-scoped model before admission. A failure
	// returns no capture, never an empty one.
	Capture(context.Context, CaptureModelCommand) (CapturedModel, error)
}

// ConversationConsent is what the conversation adapter asks of consent.
type ConversationConsent interface {
	// Bind builds the Send guard of one conversation. The guard keeps the grant
	// itself, so revoking or replacing the approval still refuses a later Send.
	Bind(BindConversationCommand) (SendGuard, error)
}

// SendGuard is the final Send guard of one conversation. The Chat owner calls it
// once per physical Send, before disclosure.
type SendGuard interface {
	Authorize(context.Context, port.SendCurrent) error
}

// CapturedModel is the model captured under one approval. It is opaque: a
// consumer only carries it from Capture to Bind, so it declares no method. Bind
// refuses every value that the capability did not capture itself. No value at
// all means that the conversation has no model to recheck.
type CapturedModel interface{}

// CaptureModelCommand is one capture under the account's retained grant.
type CaptureModelCommand struct {
	Account     *port.ApprovedAccount
	Capture     port.ModelSelectionCapture
	Scope       port.AccountScope
	Observation port.AccountObservation
	Clock       port.AccountClock
}

// BindConversationCommand names the conversation a guard belongs to.
type BindConversationCommand struct {
	Account  *port.ApprovedAccount
	Original port.TurnBinding
	Selected string
	Model    CapturedModel
}
