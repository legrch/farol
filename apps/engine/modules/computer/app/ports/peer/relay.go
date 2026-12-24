package peer

import (
	"context"
)

// The relay joins one live Chat turn to Computer: one read or mutation per
// relay call, and the receipt of its return. These are the ports of the Chat
// turn; the values and ports of the route are in ports/capability.

// RelayChat selects the live Chat turn behind one handle.
type RelayChat interface {
	Select(string) (RelayTurn, error)
}

// RelayConversation is the identity of the original conversation handle. Its
// values are comparable and equal only for that one handle; no ID rebuilds it.
type RelayConversation any

// RelayTurn is one selected Chat turn.
type RelayTurn interface {
	Conversation() RelayConversation
	// Binding is the identity the handle was registered with.
	Binding() IntentBinding
	// Correlate reads the live correlation of the turn.
	Correlate(context.Context) (RelayCorrelation, error)
	// Open captures the current-turn owner of this handle.
	Open() (RelayAdmission, error)
	// Begin records the call's Computer request durably in Chat.
	Begin(context.Context, RelayCorrelation, string) (RelayCall, error)
}

// RelayCorrelation is the correlation Chat published for one turn.
type RelayCorrelation interface {
	Binding() IntentBinding
}

// RelayAdmission is the captured current-turn owner of one handle.
type RelayAdmission interface {
	// Check refuses unless the binding is still the current turn.
	Check(context.Context, IntentBinding) error
	// Guard is the owner as a route's admission.
	Guard() (CurrentTaskAdmission, error)
}

// RelayCall is one durable Computer request of a turn. It has no retry.
type RelayCall interface {
	// Return tells Chat that the call's result was returned to the host.
	Return(context.Context) error
}
