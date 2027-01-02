package handoff

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func stopping(taskID, dispatchID, operation string) StopHandoffCommand {
	return StopHandoffCommand{
		OperationID:    operation,
		DeadlineMillis: deadline(),
		TaskID:         taskID,
		DispatchID:     dispatchID,
	}
}

func TestStopAsksCodexAndTellsTheEndApart(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		if restarted {
			e = e.restart()
		}
		if _, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "stale", "stop")); !errors.Is(err, domain.ErrDispatch) || e.Codex.Sent() != 1 {
			t.Fatal("stale dispatch", err)
		}
		for range 2 {
			out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop"))
			if err != nil || !out.Requested || out.Ended || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 {
				t.Fatal(restarted, out, err)
			}
		}
		if s := e.status(id); !s.Row.CancelRequested || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) {
			t.Fatal(s)
		}
		if _, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer")); err == nil || e.Codex.Sent() != 2 {
			t.Fatal("steered a stopped turn", err)
		}
		// It finished first: the end is stored, the control stays withdrawn.
		e.Codex.End("op", task.Completed, "done")
		if s := e.status(id); s.Row.Lifecycle != task.Completed {
			t.Fatal(s)
		}
		snapshot, err := e.Store.FindTask(context.Background(), id)
		if err != nil || snapshot.Task.Admission().State != task.AdmissionRevoked || snapshot.Task.Result() != "done" {
			t.Fatal("a late completion gave control back", snapshot, err)
		}
		if out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Ended || e.Codex.Sent() != 2 {
			t.Fatal(out, err)
		}
		// The next turn is another one: what is told of the stopped one stays.
		if next, err := e.call(handofffixture.Allowed).ContinueHandoff(context.Background(), ContinueHandoffCommand(following(id, "op", "next"))); err != nil || next.Receipt.State != task.Known {
			t.Fatal("a task without control takes no next turn", next, err)
		}
		if out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Ended || e.Codex.Sent() != 3 {
			t.Fatal(out, err)
		}
	}
}

func TestStopNeedsOnlyTheStopCapability(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Grant.Capabilities = task.Capabilities{Create: true}
	if _, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); !errors.Is(err, domain.ErrUnsupported) || e.Codex.Sent() != 1 {
		t.Fatal(err)
	}
	e.Grant.Capabilities = task.Capabilities{Cancel: true}
	e.Codex.Down = true // A turn that cannot be observed can still be stopped.
	if out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Requested || out.Ended {
		t.Fatal(out, err)
	}
}

// neverKnown is told for good: neither a refusal nor something to ask about again.
var neverKnown = task.Receipt{
	State: task.Uncertain,
	Code:  task.NeverKnown,
}

// A person who sees a turn run can stop it, whatever became of the effect before.
// That one stays unknown for good and is never sent again.
func TestARunningTurnCanBeStoppedBesideAnUnknownEffect(t *testing.T) {
	for _, before := range []task.Action{task.Message, task.Cancel} {
		for _, restarted := range []bool{false, true} {
			e := start(t)
			id := e.created("op")
			first := func() (task.Receipt, error) {
				if before == task.Cancel {
					out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "first"))
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
				out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "first"))
				if err != nil {
					return task.Receipt{}, err
				}
				return out.Receipt, nil
			}
			e.Codex.Lost = "start" // Nothing shows whether Codex took it.
			if receipt, err := first(); err != nil || receipt.State != task.Uncertain {
				t.Fatal(receipt, err)
			}
			e.Codex.Lost = ""
			if restarted {
				e = e.restart()
			}
			if s := e.status(id); s.Row.Pending != before || s.Capabilities != (task.Capabilities{Cancel: true}) {
				t.Fatal("stop is not offered", s)
			}
			// Nobody sees the turn run: nothing is given up for a stop that may not
			// be needed.
			stored := e.Bytes()
			e.Codex.Down = true
			if _, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); !errors.Is(err, domain.ErrUnavailable) || !bytes.Equal(stored, e.Bytes()) {
				t.Fatal(err)
			}
			// The next try succeeds although the reading client lost its connection.
			e.Codex.Down = false
			e.status(id)
			for _, client := range e.Clients {
				client.Severed.Store(true)
			}
			out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop"))
			if err != nil || !out.Requested || !out.Receipt.CancelRequested || e.Codex.Sent() != 3 || e.Codex.Dispatched[2].OperationID != "stop" {
				t.Fatal(before, restarted, out, err)
			}
			if receipt, err := first(); err != nil || receipt != neverKnown || e.Codex.Sent() != 3 {
				t.Fatal("the unknown effect was told as known, or sent again", receipt, err)
			}
			e.Codex.End("op", task.Interrupted, "")
			if next, err := e.call(handofffixture.Allowed).ContinueHandoff(context.Background(), ContinueHandoffCommand(following(id, "op", "next"))); err != nil || next.Receipt.State != task.Known {
				t.Fatal("the stopped task takes no next turn", next, err)
			}
		}
	}
}

// The approval goes after the turn was seen to run and before the stop is stored.
// The turn runs on then, and what became of the message can still be learned.
func TestAStopThatIsRefusedGivesNothingUp(t *testing.T) {
	refusals := 0
	for at, stored := 0, false; !stored; at++ {
		e := start(t)
		id := e.created("op")
		e.Codex.Lost, e.Codex.Unread = "turn", true // Codex has it, and does not show it yet.
		if out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		e.Codex.Lost = ""
		before, asked := e.Bytes(), 0
		command := stopping(id, "op", "stop")
		caller := func(context.Context) error {
			if asked++; asked > at {
				return domain.ErrUnavailable
			}
			return nil
		}
		_, err := e.sending(caller).StopHandoff(context.Background(), command)
		op, lookup := e.Store.FindOperation(context.Background(), "stop")
		if lookup != nil {
			t.Fatal(lookup)
		}
		if stored = op != nil; stored {
			continue
		}
		if refusals++; err == nil || errors.Is(err, domain.ErrUnknown) || !bytes.Equal(before, e.Bytes()) {
			t.Fatal(at, "a refused stop changed the journal", err)
		}
		e.Codex.Unread = false
		e.Codex.End("op", task.Completed, "done")
		e.status(id)
		if op, err := e.Store.FindOperation(context.Background(), "steer"); err != nil || op.Receipt.State != task.Known {
			t.Fatal(at, "the message was given up", op, err)
		}
	}
	if refusals < 4 { // Two are asked by this service, and two where it is stored.
		t.Fatal("never refused after the turn was seen", refusals)
	}
}

func TestAStopOfATurnThatHasEndedSaysSo(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.End("op", task.Completed, "done")
	out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop"))
	if err != nil || !out.Requested || !out.Ended || out.Receipt.State != task.Rejected || e.Codex.Sent() != 1 {
		t.Fatal(out, err)
	}
	if _, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "again")); !errors.Is(err, domain.ErrState) {
		t.Fatal(err)
	}
}

// Codex told that the turn ended, and still lists it as running. The journal has that
// report also for a later run, and no way of a stop goes past it.
func TestATurnReportedAsEndedIsNotStoppedWhateverCodexLists(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		if s := e.status(id); !s.Capabilities.Cancel {
			t.Fatal("a running turn takes no stop", s)
		}
		if err := e.Codex.Report("op", task.ExecutionEvent{
			EventID:           "end",
			Kind:              task.ProviderTerminal,
			ReportedLifecycle: task.Completed,
		}); err != nil {
			t.Fatal(err)
		}
		if restarted {
			e = e.restart()
		}
		if s := e.status(id); s.Capabilities.Cancel || s.Row.Lifecycle != task.Running {
			t.Fatal("a stop is offered", s)
		}
		stored := e.Bytes()
		if out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); !errors.Is(err, domain.ErrState) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
			t.Fatal(out, err)
		}
		if out, err := e.owner(&handofffixture.OwnerWay{E: e.Engine}).StopHandoff(context.Background(), pressing(id, "press")); !errors.Is(err, domain.ErrState) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
			t.Fatal(out, err)
		}
	}
}
