package relay

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

type returns struct {
	seen *conversation.ComputerReturn
	err  error
}

func (r *returns) AcknowledgeReturn(_ context.Context, ack *conversation.ComputerReturn) error {
	r.seen = ack
	return r.err
}

func TestTurnWithoutAHandleReturnsTheContractRefusal(t *testing.T) {
	turn := NewTurn(published(), nil, unavailable)
	var failure *conversation.Failure
	if value, err := turn.Correlate(context.Background()); value != nil || !errors.As(err, &failure) {
		t.Fatal(value, err)
	}
	if owner, err := turn.Open(); owner != nil || !errors.As(err, &failure) {
		t.Fatal(owner, err)
	}
	correlation := NewCorrelation(conversation.ComputerContext{Binding: published()})
	if correlation.Binding() != portBinding(published()) {
		t.Fatal(correlation.Binding())
	}
	if call, err := turn.Begin(context.Background(), correlation, "call"); call != nil || !errors.As(err, &failure) {
		t.Fatal(call, err)
	}
	if call, err := turn.Begin(context.Background(), nil, "call"); call != nil || err == nil || err.Error() != "chat_computer_correlation_foreign" {
		t.Fatal(call, err)
	}
}

func TestReturnAcknowledgesTheExactCorrelationAndCall(t *testing.T) {
	published := conversation.ComputerContext{Binding: published(), UserTurnID: "user", ReplyID: "reply", SourceSequence: 7}
	lost := errors.New("lost")
	actual := &returns{err: lost}
	c := &call{actual: actual, context: published, id: "call"}
	if err := c.Return(context.Background()); err != lost || *actual.seen != (conversation.ComputerReturn{Context: published, CallID: "call", Returned: true}) {
		t.Fatal(err, actual.seen)
	}
}
