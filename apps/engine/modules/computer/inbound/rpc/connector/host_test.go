package connector

import (
	"context"
	"errors"
	"reflect"
	"testing"

	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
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

func TestShutdownClosesTheLogBeforeCheckingForASession(t *testing.T) {
	closed := false
	var bounded context.Context
	err := Shutdown(func(ctx context.Context) error {
		bounded = ctx
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("unbounded shutdown")
		}
		return Settle(ctx, func() { closed = true }, func() *sessionsvc.Service[int] {
			if !closed {
				t.Fatal("session checked while the log was open")
			}
			return nil
		})
	})
	if err != nil || !closed || bounded.Err() != context.Canceled {
		t.Fatal(closed, err)
	}
}

func TestCompositionFailureDoesNotPublishTheCause(t *testing.T) {
	if CompositionFailure(nil) != nil || !reflect.DeepEqual(CompositionFailure(errors.New("journal")), workspacect.StoreUnavailable()) {
		t.Fatal("unexpected refusal")
	}
}
