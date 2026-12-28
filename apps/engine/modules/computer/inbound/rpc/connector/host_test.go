package connector

import (
	"reflect"
	"testing"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestOwnedNeedsEveryOwner(t *testing.T) {
	if err := Owned(); err != nil {
		t.Fatal(err)
	}
	if err := Owned(true, true); err != nil {
		t.Fatal(err)
	}
	if err := Owned(true, false); !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
		t.Fatal(err)
	}
}

func TestChatHostServesOnlyItsOwnRoot(t *testing.T) {
	peer := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	complete := ChatHost{Facade: true, Peer: peer, Owner: "owner"}
	if err := complete.Serves(peer, "owner"); err != nil {
		t.Fatal(err)
	}
	blind, foreign, stranger := complete, complete, complete
	blind.Facade, foreign.Peer.BackendGeneration, stranger.Owner = false, "other", "other"
	for name, host := range map[string]ChatHost{"facade": blind, "peer": foreign, "owner": stranger} {
		if err := host.Serves(peer, "owner"); !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, err)
		}
	}
}
