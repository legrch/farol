package admission

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
)

func TestChatSendNeverInspectsWithoutALiveDispatch(t *testing.T) {
	if out, err := NewChatSend(nil); out != nil || err == nil {
		t.Fatal("nil Send source constructed")
	}
	// A contract without a dispatch owner refuses with Chat's own failure; the
	// adapter must answer in the Computer vocabulary.
	peer, err := NewChatSend(&conversationpeer.SendCurrent{})
	if err != nil {
		t.Fatal(err)
	}
	var nilPeer *ChatSend
	for _, current := range []*ChatSend{peer, nilPeer, {}} {
		requireFailure(t, current.WithCurrent(context.Background(), func(*authority.Binding) error {
			t.Fatal("missing dispatch was inspected")
			return nil
		}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
}
