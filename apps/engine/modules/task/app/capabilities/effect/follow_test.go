package effect_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// Another task took the folder since the turn ended.
func TestContinueDoesNotShareTheFolder(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	e.Codex.End("op", task.Completed, "")
	e.Created("second")
	if _, err := e.call(handofffixture.Allowed).Continue(context.Background(), following(id, "op", "next")); !errors.Is(err, domain.ErrBusy) || e.Codex.Sent() != 2 {
		t.Fatal("two workers in one folder", err)
	}
	e.Codex.End("second", task.Completed, "")
	if out, err := e.call(handofffixture.Allowed).Continue(context.Background(), following(id, "op", "next")); err != nil || out.Receipt.State != task.Known {
		t.Fatal("the other one has ended", out, err)
	}
}

func TestContinueCannotReuseThePreviousCommandGrant(t *testing.T) {
	e := start(t)
	id := e.Created("first")
	e.Codex.End("first", task.Completed, "saved")
	e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
		access := publication.AgentAccess{
			Allowed:  true,
			Commands: "workspace",
			Read:     true,
			Write:    true,
		}
		return access.Covers(q.Sandbox), nil
	}
	out, err := e.call(handofffixture.Allowed).Continue(context.Background(), following(id, "first", "next"))
	if err != domain.ErrUnsupported || out != nil || e.Codex.Sent() != 1 {
		t.Fatal(out, err, e.Codex.Sent())
	}
}

// The approval changed and nothing else: the task stays the caller's.
func TestAFollowUpUnderARenewedGrantUsesANewClient(t *testing.T) {
	e := start(t)
	id := e.Created("op")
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
