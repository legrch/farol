package authority

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

func acquire(t *testing.T, s *Service, connection context.Context) *AcquireResult {
	t.Helper()
	// The request ends before its hold does.
	request, end := context.WithCancel(context.Background())
	defer end()
	result, err := s.Acquire(request, AcquireCommand{Connection: connection})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func giveBack(t *testing.T, s *Service, connection context.Context, id string) {
	t.Helper()
	if _, err := s.Release(context.Background(), ReleaseCommand{ID: id, Connection: connection}); err != nil {
		t.Fatal(err)
	}
}

func TestTheCheckHoldsTheSlot(t *testing.T) {
	s, w := open(t)
	slot, ctx := s.deps.Slot.(worldSlot).CheckSlot.(*admission.Slot), context.Background()
	check := acquire(t, s, ctx)
	if check.Status != Done || check.ID == "" || reservationOf(s).Changing() || !slot.Busy() {
		t.Fatalf("%+v", check)
	}
	giveBack(t, s, ctx, check.ID)
	if slot.Busy() || reservationOf(s).Changing() {
		t.Fatal("held after its release")
	}
	// The slot is another's, which no check waits for.
	free, _ := slot.Claim()
	if got := acquire(t, s, ctx); got.Status != Refused || got.Code != "CONNECTOR_ALREADY_RUNNING" || got.ID != "" {
		t.Fatalf("%+v", got)
	}
	free()
	w.closed = true
	if got := acquire(t, s, ctx); got.Status != Refused || got.Code != codeTransition || slot.Busy() {
		t.Fatalf("%+v", got)
	}
}
