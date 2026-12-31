package container

import (
	"context"
	"testing"
)

// A runtime that lacks a required owner offers no method at all.
func TestIncompleteRuntimeOffersNoMethods(t *testing.T) {
	chat := newChatComputerFixture(t)
	computer, _, _, _ := chat.computer(t)
	exchange, err := BrowserExchange(context.Background(), chat.ingress.Peer())
	if err != nil {
		t.Fatal(err)
	}
	for name, rt := range map[string]*container{"absent": nil, "zero": {}, "no ingress": {chats: chatOwners{conversations: chat.ingress, browser: exchange}}, "no browser": {chats: chatOwners{conversations: chat.ingress}, computers: computerOwners{ingress: computer}}, "no conversation": {chats: chatOwners{browser: exchange}, computers: computerOwners{ingress: computer}}} {
		if methods, err := rt.Methods(); methods != nil || err == nil || err.Error() != "native_runtime_unavailable" {
			t.Fatal(name, len(methods), err)
		}
	}
	var absent *container
	if err := absent.Close(); err != nil {
		t.Fatal("an absent runtime has nothing to release", err)
	}
}
