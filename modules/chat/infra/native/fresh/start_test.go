//go:build darwin || linux

package fresh

import (
	"context"
	"testing"
)

func TestStartClaimsOnlyForAFreshStart(t *testing.T) {
	root := claimRoot(t)
	for _, mode := range []string{"", "normal", "Fresh"} {
		session, chat, err := Start(context.Background(), mode, root, "generation-1")
		if session != nil || chat != root || err != nil {
			t.Fatal(mode, session, chat, err)
		}
		if session.StoreMode("open") != "open" || session.StoreMode("create") != "create" || session.Reverify() != nil {
			t.Fatal(mode, "a start without a session changed its stores or lost a claim")
		}
	}
	session, chat, err := Start(context.Background(), "fresh", root, "generation-1")
	if err != nil {
		t.Fatal(err)
	}
	if chat != session.Root() || chat == root || session.StoreMode("open") != "create" || session.Reverify() != nil {
		t.Fatal("fresh start kept the old root or its stores", chat)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if session.Reverify() == nil {
		t.Fatal("released claim still confirmed")
	}
}

func TestStartKeepsTheRootWhenTheClaimFails(t *testing.T) {
	root := claimRoot(t)
	session, chat, err := Start(context.Background(), "fresh", root, "")
	if session != nil || chat != root || err == nil || err.Error() != inputText {
		t.Fatal(session, chat, err)
	}
}
