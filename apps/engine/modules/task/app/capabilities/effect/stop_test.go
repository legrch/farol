package effect_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// The stop is sent by then, so it does not read as refused.
func TestAWithheldStopIsUnknown(t *testing.T) {
	e := start(t)
	command := stopping(e.Created("op"), "op", "stop")
	caller := func(context.Context) error {
		if op, err := e.Store.FindOperation(context.Background(), "stop"); err != nil || op != nil && op.Settled {
			return domain.ErrUnavailable
		}
		return nil
	}
	if out, err := e.call(caller).Stop(context.Background(), command); !errors.Is(err, domain.ErrUnknown) || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
}

func TestAStopDoesNotNeedTheClientThatStartedTheTurn(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	e.Clients[0].Blocked.Store(true)
	if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested || !e.Clients[0].Closed.Load() {
		t.Fatal(out, err)
	}
	// A message is not worth that: its turn goes on without it.
	e = start(t)
	id = e.Created("op")
	e.Clients[0].Blocked.Store(true)
	if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err == nil || e.Codex.Sent() != 1 {
		t.Fatal(out, err)
	}
}

func TestATurnThatIsNotKnownCannotBeStopped(t *testing.T) {
	e := start(t)
	e.Codex.Lost = "thread"
	out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	stored := e.Bytes()
	if _, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(out.TaskID, "op", "stop")); !errors.Is(err, domain.ErrState) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(err)
	}
}

// The turn may end, and say so, between the acknowledgement of its stop and the
// journal's receipt for it. Neither fact costs the other, or the connection.
func TestTheEndOfAStoppedTurnMayComeBeforeItsReceiptIsStored(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	var reported error
	e.Codex.Taken = func() {
		e.Codex.End("op", task.Interrupted, "")
		reported = e.Codex.Report("op", task.ExecutionEvent{
			EventID:           "end",
			Kind:              task.ProviderTerminal,
			ReportedLifecycle: task.Interrupted,
		})
	}
	out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop"))
	if err != nil || reported != nil || e.Clients[0].Closed.Load() {
		t.Fatal("the end of the turn was refused", reported, out, err)
	}
	if out.Receipt.State != task.Known || !out.Receipt.CancelRequested || !out.Ended {
		t.Fatal(out)
	}
	snapshot, err := e.Store.FindTask(context.Background(), id)
	if err != nil || snapshot.Task.Lifecycle() != task.Interrupted || snapshot.Task.Admission().State != task.AdmissionRevoked {
		t.Fatal(snapshot, err)
	}
	if next, err := e.call(handofffixture.Allowed).Continue(context.Background(), following(id, "op", "next")); err != nil || next.Receipt.State != task.Known {
		t.Fatal(next, err)
	}
}

// Whoever held the grant of the way that only stops could start, steer or go on
// with nothing over it.
func TestTheWayThatOnlyStopsStartsAndSteersNothing(t *testing.T) {
	e := start(t)
	id := e.Created("op")
	e.Grant = *(&handofffixture.OwnerWay{E: e.Engine}).StopsOnly().Only
	if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "message")); out != nil || err == nil {
		t.Fatal("message", out, err)
	}
	e.Codex.End("op", task.Completed, "")
	if out, err := e.call(handofffixture.Allowed).Continue(context.Background(), following(id, "op", "continue")); out != nil || err == nil {
		t.Fatal("continue", out, err)
	}
	if out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("create")); out != nil || err == nil {
		t.Fatal("create", out, err)
	}
	if e.Codex.Sent() != 1 {
		t.Fatal("sent", e.Codex.Sent())
	}
}
