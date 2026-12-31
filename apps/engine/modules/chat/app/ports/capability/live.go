package capability

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

var (
	// ErrHandleRefused: no turn is retained under that handle.
	ErrHandleRefused = errors.New("chat_handle_refused")
	// ErrOperationRefused: the operation was spent before, or its caller had left.
	ErrOperationRefused = errors.New("chat_ingress_refused")
	// ErrNoTime refuses a look at a page for which the caller left no time. Nothing
	// was asked, and the turn goes on.
	ErrNoTime = errors.New("chat_progress_without_time")
)

// Sender gives one queued turn its page and has its message sent once. Sent says
// whether the message was sent; without a free page the turn stays queued, which
// is no error.
type Sender interface {
	Send(ctx context.Context, handle string) (sent bool, err error)
}

// Turns is the one owner of the live turns. The reads pass on ErrBusy, after
// which the same read may be asked again.
type Turns interface {
	Sender
	// Create admits one turn. After an error the turn may exist.
	Create(ctx context.Context, asked NewTurn) (handle string, binding turn.TurnBinding, err error)
	// Start admits the turn of an owner-confirmed account. A *domain.TurnRefusal of
	// the domain is known to have admitted nothing.
	Start(ctx context.Context, asked TurnStart) (*StartedTurn, error)
	// Retain binds an externally admitted conversation and its guard to one
	// handle.
	Retain(handle string, binding turn.TurnBinding, live LiveConversation, beforeSend func(context.Context) error) error
	// Observe takes the one next step of the turn. deadlineMillis bounds the
	// look at its page, and is zero where there is no time for one.
	Observe(ctx context.Context, handle string, deadlineMillis uint64) error
	Read(ctx context.Context, handle string) (turn.TurnBinding, conversation.Result, error)
	ReadEvents(ctx context.Context, handle string, after uint64) ([]stream.Frame, error)
	State(ctx context.Context, handle string) (turn.TurnBinding, conversation.State, error)
	Acknowledge(ctx context.Context, handle, resultID string) error
	AcknowledgeFrame(ctx context.Context, handle string, sequence uint64) (stream.AckStatus, error)
}

// NewTurn is one new turn. Previous names the handle it follows; without one the
// turn begins a conversation. The caller has validated the operation ID.
type NewTurn struct {
	OperationID, SessionID string
	Previous               *string
	Prompt                 string
	Required               selection.RequiredControls
	Selection              selection.Selection
	Resolution             selection.ModelResolution
}

// TurnStart is one owner-confirmed account observation and configured request.
type TurnStart struct {
	OperationID, SessionID, Prompt string
	Policy                         selection.TaskPolicy
	Request                        selection.ModelRequest
	Profiles                       []selection.BrowserProfile
	Observation                    approval.AccountObservation
}

// StartedTurn names the admitted turn and the capture it was built from.
type StartedTurn struct {
	Handle  string
	Binding turn.TurnBinding
	Capture selection.Capture
}
