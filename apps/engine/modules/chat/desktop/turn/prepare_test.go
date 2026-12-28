package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

func TestChatPrepareWithoutARetainedHandleStaysUnknown(t *testing.T) {
	f := newChatStartFixture(t)
	if _, err := f.ingress.facade.Create(context.Background(), published(conversation.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 1})); err != nil {
		t.Fatal(err)
	}
	handle, full, err := f.ingress.Next(context.Background(), stepDeadline())
	if handle != "" || full || err == nil || err.Error() != "chat_prepared_owner_unknown" {
		t.Fatal("a prepared turn without a handle was not left unknown", handle, full, err)
	}
}

// Capacity is the only known outcome of a failed preparation: any other failure is
// returned as it is.
func TestChatPrepareOtherFailureStaysUnknown(t *testing.T) {
	f := newChatFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	handle, full, err := f.ingress.Next(ctx, stepDeadline())
	if handle != "" || full || !errors.Is(err, lifecycle.Cancelled) {
		t.Fatal(handle, full, err)
	}
}
