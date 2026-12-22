package turn

import (
	"context"
	"errors"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/transport/desktop"
)

func TestChatPrepareWithoutARetainedHandleStaysUnknown(t *testing.T) {
	f := newChatStartFixture(t)
	if _, err := f.ingress.facade.Create(context.Background(), chatAccountAuthorizationInput()); err != nil {
		t.Fatal(err)
	}
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.prepare", "unowned-prepare", wire.ChatDeadline{DeadlineMillis: desktop.Decimal(uint64(time.Now().Add(10 * time.Second).UnixMilli()))})
	if out != nil || err == nil || err.Error() != "chat_prepared_owner_unknown" {
		t.Fatal("a prepared turn without a handle was not left unknown", out, err)
	}
}

// Capacity is the only refused outcome of prepare: any other contract failure is
// returned unclassified, even one that says never to retry.
func TestChatPrepareOtherFailureStaysUnknown(t *testing.T) {
	f := newChatFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := chatStartWireCallContext(ctx, t, f.ingress, "chat.conversation.prepare", "cancelled-prepare", wire.ChatDeadline{DeadlineMillis: soon()})
	var failure *conversation.Failure
	if out != nil || !errors.As(err, &failure) || failure.Code == "CHAT_CAPACITY" || failure.Retry != "never" {
		t.Fatal(out, err)
	}
}
