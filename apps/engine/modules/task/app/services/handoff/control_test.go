package handoff

import (
	"context"
	"testing"
)

func TestTheEventsOfARunningTurnDoNotCostItsControl(t *testing.T) {
	e := start(t)
	id := e.created("op")
	op, err := e.store.Lookup(context.Background(), "op")
	if err != nil || len(op.Events.Events) != 1 {
		t.Fatal("the event is not stored", op, err)
	}
	if s := e.status(id); !s.Capabilities.Message || e.clients[0].closed.Load() {
		t.Fatal("an event ended the control of its turn", s)
	}
}
