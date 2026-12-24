package turn

import (
	"context"
	"errors"
	"testing"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

func TestChatPrepareWithoutARetainedHandleStaysUnknown(t *testing.T) {
	f := newChatStartFixture(t)
	if _, err := f.ingress.facade.Create(context.Background(), chatAccountAuthorizationInput()); err != nil {
		t.Fatal(err)
	}
	handle, full, err := f.ingress.Next(context.Background(), stepDeadline())
	if handle != "" || full || err == nil || err.Error() != "chat_prepared_owner_unknown" {
		t.Fatal("a prepared turn without a handle was not left unknown", handle, full, err)
	}
}

// Capacity is the only known outcome of a failed preparation: any other contract
// failure is returned as it is, even one that says never to retry.
func TestChatPrepareOtherFailureStaysUnknown(t *testing.T) {
	f := newChatFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	handle, full, err := f.ingress.Next(ctx, stepDeadline())
	var failure *conversation.Failure
	if handle != "" || full || !errors.As(err, &failure) || failure.Code == "CHAT_CAPACITY" || failure.Retry != "never" {
		t.Fatal(handle, full, err)
	}
}
