package relay

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

var errCorrelationForeign = errors.New("chat_computer_correlation_foreign")

// turn is one registered conversation handle and its registered identity.
type turn struct {
	live        *conversation.Handle
	binding     conversation.Binding
	unavailable func() error
}

// NewTurn is the port view of one published handle.
func NewTurn(binding conversation.Binding, live *conversation.Handle, unavailable func() error) peer.RelayTurn {
	return &turn{live: live, binding: binding, unavailable: unavailable}
}

// Conversation is the handle itself: its pointer identity keys the turn chain.
func (t *turn) Conversation() peer.RelayConversation { return t.live }

func (t *turn) Binding() peer.IntentBinding { return portBinding(t.binding) }

func (t *turn) Correlate(ctx context.Context) (peer.RelayCorrelation, error) {
	value, err := t.live.ComputerContext(ctx)
	if err != nil {
		return nil, err
	}
	return NewCorrelation(*value), nil
}

func (t *turn) Open() (peer.RelayAdmission, error) {
	current, err := t.live.Admission()
	if err != nil {
		return nil, err
	}
	return NewAdmission(current, t.unavailable), nil
}

// Begin accepts only a correlation this adapter read.
func (t *turn) Begin(ctx context.Context, read peer.RelayCorrelation, callID string) (peer.RelayCall, error) {
	selected, ok := read.(correlation)
	if !ok {
		return nil, errCorrelationForeign
	}
	actual, err := t.live.BeginComputer(ctx, selected.value, callID)
	if err != nil {
		return nil, err
	}
	return &call{actual: actual, context: selected.value, id: callID}, nil
}

// NewCorrelation is the port view of one published correlation.
func NewCorrelation(value conversation.ComputerContext) peer.RelayCorrelation {
	return correlation{value: value}
}

// correlation is the Chat correlation exactly as it was published.
type correlation struct{ value conversation.ComputerContext }

func (c correlation) Binding() peer.IntentBinding { return portBinding(c.value.Binding) }

// returner is the one effect of a published Chat call.
type returner interface {
	AcknowledgeReturn(context.Context, *conversation.ComputerReturn) error
}

type call struct {
	actual  returner
	context conversation.ComputerContext
	id      string
}

func (c *call) Return(ctx context.Context) error {
	return c.actual.AcknowledgeReturn(ctx, &conversation.ComputerReturn{Context: c.context, CallID: c.id, Returned: true})
}
