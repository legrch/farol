package intent_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

func TestSendIsGuardedInItsOrder(t *testing.T) {
	ctx := context.Background()
	w, _, _ := promotedWorld(t)
	owner := w.owner(t)
	// A follow-up keeps the ceiling under its own current turn.
	send := sendFake{currentFunc: owner.turn("followup", "send"), w: w}
	w.hooks["send"] = func() {
		if w.effects.held || w.state.held {
			t.Error("a Send took a root gate")
		}
	}
	if err := owner.authorize(ctx, send); err != nil {
		t.Fatal(err)
	}
	// The issuer correlates once, then the snapshot is read under the guards:
	// Access, activation, account grant, exact Send.
	want := []string{"account-facts", "new-issuer", "issue", "activation", "grant", "send", "access", "activation", "grant", "send"}
	if !slices.Equal(w.log, want) {
		t.Fatal(w.log)
	}
}

func TestSendRefusals(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("failure")
	for _, at := range []string{"account-facts", "new-issuer", "issue", "activation", "grant", "send", "access"} {
		w, _, _ := promotedWorld(t)
		owner := w.owner(t)
		w.fail[at] = failure
		if err := owner.authorize(ctx, sendFake{currentFunc: owner.turn("turn", "send"), w: w}); !errors.Is(err, failure) {
			t.Fatal(at, err)
		}
	}
	w, _, _ := promotedWorld(t)
	owner := w.owner(t)
	if err := owner.authorize(ctx, nil); outcome(err) != "read_intent_authority_unavailable" {
		t.Fatal(err)
	}
	for _, turn := range []string{"", "other-participant"} {
		send := sendFake{currentFunc: owner.turn(turn, "send"), w: w}
		if turn != "" {
			binding := owner.binding
			binding.ParticipantID = "other"
			other := ownerFake{w: w, binding: binding}
			send.currentFunc = other.turn("turn", "send")
		}
		if err := owner.authorize(ctx, send); outcome(err) != "read_intent_authority_crossed" {
			t.Fatal(turn, err)
		}
	}
	// A later authority withdrawal closes the fence of the original admission.
	w.active = false
	if err := owner.authorize(ctx, sendFake{currentFunc: owner.turn("turn", "send"), w: w}); err == nil || err.Error() != "crossed" {
		t.Fatal(err)
	}
}

func TestDisclosurePrecheckMatchesTheOriginalTurn(t *testing.T) {
	ctx := context.Background()
	w, _, _ := promotedWorld(t)
	owner := w.owner(t)
	if err := owner.before(ctx); err != nil {
		t.Fatal(err)
	}
	// It reads the route of the admission: activation and the original turn.
	want := []string{"issue", "activation", "chat-admission", "access", "activation", "chat-admission"}
	if !slices.Equal(w.log, want) {
		t.Fatal(w.log)
	}
	for _, at := range []string{"issue", "access"} {
		w.fail = map[string]error{at: errors.New("failure")}
		if err := owner.before(ctx); err == nil || err.Error() != "failure" {
			t.Fatal(at, err)
		}
	}
	w.fail = map[string]error{}
	owner.binding = peer.IntentBinding{TurnID: "other"}
	if err := owner.before(ctx); outcome(err) != "read_intent_authority_crossed" {
		t.Fatal(err)
	}
}
