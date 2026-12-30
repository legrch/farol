package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The approval changed and nothing else: the task stays the caller's.
func TestAFollowUpUnderARenewedGrantUsesANewClient(t *testing.T) {
	e := start(t)
	id := e.created("op")
	renewed := e.grant.Selection.(selection)
	renewed.approval = "renewed"
	e.grant.Selection = renewed
	before := len(e.clients)
	if out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	if !e.clients[0].closed.Load() || len(e.clients) == before {
		t.Fatal("the client of the old grant is still used")
	}
}
