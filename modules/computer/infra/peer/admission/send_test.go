package admission

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/computer/app/port"
)

func TestChatSendNeverInspectsWithoutALiveDispatch(t *testing.T) {
	if out, err := NewChatSend(nil); out != nil || err == nil {
		t.Fatal("nil Send source constructed")
	}
	// A contract without a dispatch owner refuses with Chat's own failure; the
	// adapter must answer in the Computer vocabulary.
	peer, err := NewChatSend(&conversation.SendCurrent{})
	if err != nil {
		t.Fatal(err)
	}
	var nilPeer *ChatSend
	for _, current := range []*ChatSend{peer, nilPeer, {}} {
		requireFailure(t, current.WithCurrent(context.Background(), func(*port.TaskBinding) error {
			t.Fatal("missing dispatch was inspected")
			return nil
		}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
}
