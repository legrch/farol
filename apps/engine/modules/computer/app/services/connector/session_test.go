package connector

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func healthTestMillis(value uint64) *uint64 { return &value }

func TestHealthOfCopiesTheOwnerObservation(t *testing.T) {
	observed := &ObserveHealthResult{State: "stale", Reason: "poll_stale", LocalReady: true, ObservedAtMillis: healthTestMillis(1),
		ValidUntilMillis: healthTestMillis(2), LastPollSuccessMillis: healthTestMillis(3), LastResponseAcceptedMillis: healthTestMillis(4), NextRetryMillis: healthTestMillis(5)}
	want := &client.ConnectorHealth{State: "stale", Reason: "poll_stale", LocalReady: true, ObservedAtMillis: healthTestMillis(1),
		ValidUntilMillis: healthTestMillis(2), LastPollSuccessMillis: healthTestMillis(3), LastResponseAcceptedMillis: healthTestMillis(4), NextRetryMillis: healthTestMillis(5)}
	if got := healthOf(observed); !reflect.DeepEqual(got, want) {
		t.Fatalf("health = %+v; want %+v", got, want)
	}
}

type slotOwner struct{ owner *Service }

func ownerSession() Session[*slotOwner] {
	return Session[*slotOwner]{Owner: func(p *slotOwner) *Service { return p.owner }, Unavailable: func() error { return errors.New("unavailable") }}
}

func TestOwnerStoppedHealthNeedsAnOwner(t *testing.T) {
	for _, parts := range []*slotOwner{nil, {}} {
		if out, err := ownerSession().ObserveOwnerStoppedHealth(context.Background(), parts, "instance"); out != nil || err == nil {
			t.Fatal(out, err)
		}
	}
}

func TestVerificationOwnerNeedsAnOwner(t *testing.T) {
	s := ownerSession()
	if s.VerificationOwner(nil) != nil || s.VerificationOwner(&slotOwner{}) != nil {
		t.Fatal("a slot without an owner verified")
	}
	if s.VerificationOwner(&slotOwner{&Service{}}) == nil {
		t.Fatal("a slot's owner is absent")
	}
}

// Without a live owner the gate runs nothing and nothing is published.
func TestALentOwnerNeedsAnOwner(t *testing.T) {
	ran, refused := false, errors.New("unavailable")
	lent := Lent{Unavailable: func() error { return refused }}
	if err := lent.WithPublication(context.Background(), func(bool) error { ran = true; return nil }); err == nil || ran {
		t.Fatal("a slot without an owner ran under its gate", err)
	}
	if err := lent.Published(context.Background()); err == nil {
		t.Fatal("a slot without an owner is published")
	}
}
