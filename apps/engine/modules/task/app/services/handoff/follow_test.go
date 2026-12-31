package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// The approval changed and nothing else: the task stays the caller's.
func TestAFollowUpUnderARenewedGrantUsesANewClient(t *testing.T) {
	e := start(t)
	id := e.created("op")
	renewed := e.Grant.Selection.(handofffixture.Selection)
	renewed.Approval = "renewed"
	e.Grant.Selection = renewed
	before := len(e.Clients)
	if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	if !e.Clients[0].Closed.Load() || len(e.Clients) == before {
		t.Fatal("the client of the old grant is still used")
	}
}
