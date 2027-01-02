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
	Create(ctx context.Context, asked NewTurn) (*CreateResult, error)
	// Start admits the turn of an owner-confirmed account. A *domain.TurnRefusal of
	// the domain is known to have admitted nothing.
	Start(ctx context.Context, asked TurnStart) (*StartedTurn, error)
	// Observe takes the one next step of the turn. deadlineMillis bounds the
	// look at its page, and is zero where there is no time for one.
	Observe(context.Context, ObserveParams) error
	Read(ctx context.Context, handle string) (*ReadResult, error)
	ReadEvents(context.Context, ReadEventsParams) ([]stream.Frame, error)
	State(ctx context.Context, handle string) (*StateResult, error)
	Acknowledge(context.Context, AcknowledgeParams) error
	AcknowledgeFrame(context.Context, AcknowledgeFrameParams) (stream.AckStatus, error)
}

type CreateResult struct {
	Handle  string
	Binding turn.TurnBinding
}

type ObserveParams struct {
	Handle         string
	DeadlineMillis uint64
}

type ReadResult struct {
	Binding turn.TurnBinding
	Result  conversation.Result
}

type ReadEventsParams struct {
	Handle string
	After  uint64
}

type StateResult struct {
	Binding turn.TurnBinding
	State   conversation.State
}

type AcknowledgeParams struct {
	Handle   string
	ResultID string
}

type AcknowledgeFrameParams struct {
	Handle   string
	Sequence uint64
}

// NewTurn is one new turn. Previous names the handle it follows; without one the
// turn begins a conversation. The caller has validated the operation ID.
type NewTurn struct {
	OperationID string
	SessionID   string
	Previous    *string
	Prompt      string
	Required    selection.RequiredControls
	Selection   selection.Selection
	Resolution  selection.ModelResolution
}

// TurnStart is one owner-confirmed account observation and configured request.
type TurnStart struct {
	OperationID string
	SessionID   string
	Prompt      string
	Policy      selection.TaskPolicy
	Request     selection.ModelRequest
	Profiles    []selection.BrowserProfile
	Observation approval.AccountObservation
}

// StartedTurn names the admitted turn and the capture it was built from.
type StartedTurn struct {
	Handle  string
	Binding turn.TurnBinding
	Capture selection.Capture
}
