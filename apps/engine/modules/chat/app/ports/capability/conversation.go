package capability

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type ConversationInput struct {
	Required   selection.RequiredControls
	Binding    turn.TurnBinding
	Selection  selection.Selection
	Resolution selection.ModelResolution
	Prompt     string
}

// Output events and retained content are explicit authorized consumer data,
// never Activity/default progress or journal fields. No usage/reasoning/token
// fields exist. Frames are observed/replayed through this SAME Chat executor.
type ConversationResult struct {
	Binding                                                               turn.TurnBinding
	ProviderConversationID, ProviderUserTurnID, ProviderReplyID, ResultID string
	Requested                                                             selection.Selection
	Observed                                                              selection.Facts
	Text                                                                  string
	Phase, Outcome, Code                                                  string
	Evidence                                                              selection.Evidence
	Complete, Acknowledged                                                bool
}

type ConversationState struct {
	Binding                turn.TurnBinding
	ProviderConversationID string
	Requested              selection.Selection
	Evidence               selection.Evidence
	Prepared               bool
	Phase                  string
	HasResult              bool
	// Unsent: the turn ended without its message.
	Unsent               bool
	DeliveryAcknowledged bool
	LifecycleSettled     bool
	Released             bool
	// FollowReady observes the latest completed, acknowledged, settled and
	// released turn. It grants no admission or future Send authority.
	FollowReady bool
}

type ConversationOwner interface {
	WithConversation(context.Context, func(ConversationState) error) error
}

var (
	// ErrBusy: work in flight held a call off. Nothing was lost, and the same call
	// may be made again.
	ErrBusy = errors.New("chat_conversation_busy")
	// ErrFull: every page is in use. Nothing was reserved, written or asked of a
	// page, and the queued turns stay queued.
	ErrFull = errors.New("chat_pages_full")
)

// LiveConversation is one admitted turn of a live conversation. Errors that a
// method does not name say nothing about what it did.
type LiveConversation interface {
	// Send asks the page once to send the turn's message, by deadline. After
	// client.ErrNotHandedOut the message was not sent and the turn has ended. After
	// ErrBusy nothing was written or asked, and the turn can still be sent.
	Send(ctx context.Context, deadline uint64) error
	// Observe takes at most one event of the page. After ErrBusy the event is
	// served again; after client.ErrNotHandedOut nothing was read.
	Observe(ctx context.Context, deadline uint64) error
	// WithConversation inspects the live state. ErrBusy: it was not inspected.
	WithConversation(ctx context.Context, inspect func(ConversationState) error) error
	// Result reads the result of an ended turn. ErrBusy: it was not read.
	Result(context.Context) (*ConversationResult, error)
	// Events reads the frames that follow after. ErrBusy: none were read.
	Events(ctx context.Context, after uint64) ([]stream.Frame, error)
	// Acknowledge and AcknowledgeFrame name none of their errors.
	Acknowledge(ctx context.Context, resultID string) error
	AcknowledgeFrame(ctx context.Context, sequence uint64) (stream.AckStatus, error)
}

// Conversations admits turns and gives them their pages.
//
// An admission that returns a conversation has admitted it, also beside an error:
// the caller keeps it reachable. Its errors are not classified: without a
// conversation a turn may still have been written.
type Conversations interface {
	// Create admits the first turn of a new conversation, with no Send guard.
	Create(context.Context, ConversationInput) (LiveConversation, error)
	// CreateAuthorized does so under the guard of its every Send.
	CreateAuthorized(context.Context, ConversationInput, SendAuthorization) (LiveConversation, error)
	// Follow admits the turn after previous, which keeps the guard of previous. A
	// previous turn of another owner is refused.
	Follow(ctx context.Context, previous LiveConversation, input ConversationInput) (LiveConversation, error)
	// PrepareNext gives the oldest queued turn a page and names it. With
	// client.ErrNotHandedOut the named turn has ended: no page was asked for it.
	// ErrFull and ErrBusy name no turn: nothing was reserved. After any other error
	// a page may be reserved.
	PrepareNext(ctx context.Context, deadline uint64) (*turn.TurnBinding, error)
}
