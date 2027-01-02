package handoff

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

type stagedGrants chan capabilityport.HandoffGrant

func (g stagedGrants) Current(ctx context.Context) (*capabilityport.HandoffGrant, error) {
	select {
	case grant := <-g:
		return &grant, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestCollectionWakesWhenProofArrivesAndPublicationReturns(t *testing.T) {
	e := handofffixture.Start(t)
	e.Created("op")
	e.Codex.End("op", task.Completed, "saved")
	e = e.Restart()
	grant, err := e.Current(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stages := make(stagedGrants)
	c := collecting(t, e, stages)
	opening(t, c)
	offer := func(g capabilityport.HandoffGrant) {
		t.Helper()
		select {
		case stages <- g:
		case <-time.After(2 * time.Second):
			t.Fatal("collector did not ask for a fresh grant")
		}
	}
	// The first pause has elapsed when the reader takes this unproved grant.
	unproved := *grant
	unproved.Control, unproved.Capabilities = false, task.Capabilities{}
	offer(unproved)
	other := *grant
	selected := other.Selection.(handofffixture.Selection)
	selected.Bound.Model = "another"
	other.Selection = selected
	c.Wake()
	offer(other)
	c.Wake()
	offer(*grant)
	e.Answered("saved")
	if err := c.Retire(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.Wake()
	if e.Codex.Sent() != 1 || len(e.Clients) != 1 {
		t.Fatal("unexpected dispatch or connection", e.Codex.Sent(), len(e.Clients))
	}
}

func TestWakeWithoutAReaderDoesNothing(t *testing.T) {
	(*Capability)(nil).Wake()
	s := served(controlling)
	s.Wake()
	s.Settle(context.Background())
	s.Wake()
}
