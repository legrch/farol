package turn

import (
	"context"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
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
