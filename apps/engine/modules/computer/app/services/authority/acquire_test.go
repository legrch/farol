package authority

import (
	"context"
	"testing"

	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func acquire(t *testing.T, s *Service, connection context.Context) *AcquireHoldResult {
	t.Helper()
	// The request ends before its hold does.
	request, end := context.WithCancel(context.Background())
	defer end()
	result, err := s.AcquireHold(request, AcquireHoldCommand{Connection: connection})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func giveBack(t *testing.T, s *Service, connection context.Context, id string) {
	t.Helper()
	if err := s.ReleaseHold(context.Background(), ReleaseHoldCommand{
		ID:         id,
		Connection: connection,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTheCheckHoldsTheSlot(t *testing.T) {
	s, w := open(t)
	targetSlot, ctx := s.deps.Slot.(*slotcap.Capability), context.Background()
	// Beside the service, over its slot, as composition has it.
	held := reservationcap.New(reservationcap.Deps{
		Desktop: w,
		Slot:    targetSlot,
	})
	check := acquire(t, s, ctx)
	if check.Status != connector.RecordDone || check.ID == "" || held.Changing() || !targetSlot.Busy() {
		t.Fatalf("%+v", check)
	}
	giveBack(t, s, ctx, check.ID)
	if targetSlot.Busy() || held.Changing() {
		t.Fatal("held after its release")
	}
	// The slot is another's, which no check waits for.
	free := targetSlot.Claim()
	if got := acquire(t, s, ctx); got.Status != connector.RecordRefused || got.Code != "CONNECTOR_ALREADY_RUNNING" || got.ID != "" {
		t.Fatalf("%+v", got)
	}
	free()
	w.closed = true
	if got := acquire(t, s, ctx); got.Status != connector.RecordRefused || got.Code != codeTransition || targetSlot.Busy() {
		t.Fatalf("%+v", got)
	}
}
