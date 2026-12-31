package handoff

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func stopping(taskID, dispatchID, operation string) StopCommand {
	return StopCommand{OperationID: operation, TaskID: taskID, DispatchID: dispatchID}
}

func TestStopAsksCodexAndTellsTheEndApart(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		if restarted {
			e = e.restart()
		}
		if _, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "stale", "stop")); !errors.Is(err, task.ErrDispatch) || e.Codex.Sent() != 1 {
			t.Fatal("stale dispatch", err)
		}
		for range 2 {
			out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop"))
			if err != nil || !out.Requested || out.Ended || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 {
				t.Fatal(restarted, out, err)
			}
		}
		if s := e.status(id); !s.Row.CancelRequested || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) {
			t.Fatal(s)
		}
		if _, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err == nil || e.Codex.Sent() != 2 {
			t.Fatal("steered a stopped turn", err)
		}
		// It finished first: the end is stored, the control stays withdrawn.
		e.Codex.End("op", task.Completed, "done")
		if s := e.status(id); s.Row.Lifecycle != task.Completed {
			t.Fatal(s)
		}
		snapshot, err := e.Store.Read(context.Background(), id)
		if err != nil || snapshot.Task.Admission.State != task.AdmissionRevoked || snapshot.Task.Result != "done" {
			t.Fatal("a late completion gave control back", snapshot, err)
		}
		if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Ended || e.Codex.Sent() != 2 {
			t.Fatal(out, err)
		}
		// The next turn is another one: what is told of the stopped one stays.
		if next, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || next.Receipt.State != task.Known {
			t.Fatal("a task without control takes no next turn", next, err)
		}
		if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Ended || e.Codex.Sent() != 3 {
			t.Fatal(out, err)
		}
	}
}

// The stop is sent by then, so it does not read as refused.
func TestAWithheldStopIsUnknown(t *testing.T) {
	e := start(t)
	command := stopping(e.created("op"), "op", "stop")
	caller := func(context.Context) error {
		if op, err := e.Store.Lookup(context.Background(), "stop"); err != nil || op != nil && op.Settled {
			return task.ErrUnavailable
		}
		return nil
	}
	if out, err := e.call(caller).Stop(context.Background(), command); !errors.Is(err, task.ErrUnknown) || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
}

func TestStopNeedsOnlyTheStopCapability(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Grant.Capabilities = task.Capabilities{Create: true}
	if _, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); !errors.Is(err, task.ErrUnsupported) || e.Codex.Sent() != 1 {
		t.Fatal(err)
	}
	e.Grant.Capabilities = task.Capabilities{Cancel: true}
	e.Codex.Down = true // A turn that cannot be observed can still be stopped.
	if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Requested || out.Ended {
		t.Fatal(out, err)
	}
}

// neverKnown is told for good: neither a refusal nor something to ask about again.
var neverKnown = task.Receipt{State: task.Uncertain, Code: task.NeverKnown}

// A person who sees a turn run can stop it, whatever became of the effect before.
// That one stays unknown for good and is never sent again.
func TestARunningTurnCanBeStoppedBesideAnUnknownEffect(t *testing.T) {
	for _, before := range []task.Action{task.Message, task.Cancel} {
		for _, restarted := range []bool{false, true} {
			e := start(t)
			id := e.created("op")
			first := func() (task.Receipt, error) {
				if before == task.Cancel {
					out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "first"))
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
				out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "first"))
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
			if _, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); !errors.Is(err, task.ErrUnavailable) || !bytes.Equal(stored, e.Bytes()) {
				t.Fatal(err)
			}
			// The next try succeeds although the reading client lost its connection.
			e.Codex.Down = false
			e.status(id)
			for _, client := range e.Clients {
				client.Severed.Store(true)
			}
			out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop"))
			if err != nil || !out.Requested || !out.Receipt.CancelRequested || e.Codex.Sent() != 3 || e.Codex.Dispatched[2].OperationID != "stop" {
				t.Fatal(before, restarted, out, err)
			}
			if receipt, err := first(); err != nil || receipt != neverKnown || e.Codex.Sent() != 3 {
				t.Fatal("the unknown effect was told as known, or sent again", receipt, err)
			}
			e.Codex.End("op", task.Interrupted, "")
			if next, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || next.Receipt.State != task.Known {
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
		if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		e.Codex.Lost = ""
		before, asked := e.Bytes(), 0
		command := stopping(id, "op", "stop")
		caller := func(context.Context) error {
			if asked++; asked > at {
				return task.ErrUnavailable
			}
			return nil
		}
		_, err := e.call(caller).Stop(context.Background(), command)
		op, lookup := e.Store.Lookup(context.Background(), "stop")
		if lookup != nil {
			t.Fatal(lookup)
		}
		if stored = op != nil; stored {
			continue
		}
		if refusals++; err == nil || errors.Is(err, task.ErrUnknown) || !bytes.Equal(before, e.Bytes()) {
			t.Fatal(at, "a refused stop changed the journal", err)
		}
		e.Codex.Unread = false
		e.Codex.End("op", task.Completed, "done")
		e.status(id)
		if op, err := e.Store.Lookup(context.Background(), "steer"); err != nil || op.Receipt.State != task.Known {
			t.Fatal(at, "the message was given up", op, err)
		}
	}
	if refusals < 4 { // Two are asked by this service, and two where it is stored.
		t.Fatal("never refused after the turn was seen", refusals)
	}
}

func TestAStopDoesNotNeedTheClientThatStartedTheTurn(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Clients[0].Blocked.Store(true)
	if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested || !e.Clients[0].Closed.Load() {
		t.Fatal(out, err)
	}
	// A message is not worth that: its turn goes on without it.
	e = start(t)
	id = e.created("op")
	e.Clients[0].Blocked.Store(true)
	if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err == nil || e.Codex.Sent() != 1 {
		t.Fatal(out, err)
	}
}

func TestAStopOfATurnThatHasEndedSaysSo(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.End("op", task.Completed, "done")
	out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop"))
	if err != nil || !out.Requested || !out.Ended || out.Receipt.State != task.Rejected || e.Codex.Sent() != 1 {
		t.Fatal(out, err)
	}
	if _, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "again")); !errors.Is(err, task.ErrState) {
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
		if err := e.Codex.Report("op", task.ExecutionEvent{EventID: "end", Kind: task.ProviderTerminal, ReportedLifecycle: task.Completed}); err != nil {
			t.Fatal(err)
		}
		if restarted {
			e = e.restart()
		}
		if s := e.status(id); s.Capabilities.Cancel || s.Row.Lifecycle != task.Running {
			t.Fatal("a stop is offered", s)
		}
		stored := e.Bytes()
		if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); !errors.Is(err, task.ErrState) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
			t.Fatal(out, err)
		}
		if out, err := e.owner(&handofffixture.OwnerWay{E: e.Engine}).Stop(context.Background(), pressing(id, "press")); !errors.Is(err, task.ErrState) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
			t.Fatal(out, err)
		}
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
	if _, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(out.TaskID, "op", "stop")); !errors.Is(err, task.ErrState) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(err)
	}
}

// The turn may end, and say so, between the acknowledgement of its stop and the
// journal's receipt for it. Neither fact costs the other, or the connection.
func TestTheEndOfAStoppedTurnMayComeBeforeItsReceiptIsStored(t *testing.T) {
	e := start(t)
	id := e.created("op")
	var reported error
	e.Codex.Taken = func() {
		e.Codex.End("op", task.Interrupted, "")
		reported = e.Codex.Report("op", task.ExecutionEvent{EventID: "end", Kind: task.ProviderTerminal, ReportedLifecycle: task.Interrupted})
	}
	out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop"))
	if err != nil || reported != nil || e.Clients[0].Closed.Load() {
		t.Fatal("the end of the turn was refused", reported, out, err)
	}
	if out.Receipt.State != task.Known || !out.Receipt.CancelRequested || !out.Ended {
		t.Fatal(out)
	}
	snapshot, err := e.Store.Read(context.Background(), id)
	if err != nil || snapshot.Task.Lifecycle != task.Interrupted || snapshot.Task.Admission.State != task.AdmissionRevoked {
		t.Fatal(snapshot, err)
	}
	if next, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || next.Receipt.State != task.Known {
		t.Fatal(next, err)
	}
}

func TestTheOwnerStopsATurnWithTheConnectorSwitchedOff(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		if restarted {
			e = e.restart()
		}
		o := e.switchedOff().owner(&handofffixture.OwnerWay{E: e.Engine})
		if _, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "theirs")); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal("the connector was not switched off", err)
		}
		for range 2 {
			out, err := o.Stop(context.Background(), pressing(id, "stop"))
			if err != nil || !out.Requested || out.Ended || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 {
				t.Fatal(restarted, out, err)
			}
		}
		if _, err := o.Stop(context.Background(), OwnerStop{OperationID: "other", TaskID: id, DispatchID: "stale"}); !errors.Is(err, task.ErrDispatch) || e.Codex.Sent() != 2 {
			t.Fatal("stale dispatch", err)
		}
		e.Codex.End("op", task.Interrupted, "")
		if out, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil || !out.Ended || e.Codex.Sent() != 2 {
			t.Fatal(out, err)
		}
	}
}

// The folder moved or its branch has a name Farol does not follow: the live route
// stands and does not pass. The turn is stopped all the same, once, and nothing
// else is sent over the way that did it.
func TestTheOwnerStopsATurnWhoseLiveRouteDoesNotPass(t *testing.T) {
	for _, refusal := range []error{task.ErrIdentity, task.ErrState, task.ErrUnavailable, task.ErrUnknown} {
		e := start(t)
		id := e.created("op")
		way := &handofffixture.OwnerWay{E: e.Engine}
		o := e.owner(way)
		e.Recheck = refusal
		if out, err := o.Stop(context.Background(), pressing(id, "none")); out != nil || err == nil || e.Codex.Sent() != 1 {
			t.Fatal(refusal, "stopped without a way", out, err)
		}
		way.StopsOnly()
		for range 2 {
			out, err := o.Stop(context.Background(), pressing(id, "stop"))
			if err != nil || !out.Requested || !out.Receipt.CancelRequested || e.Codex.Sent() != 2 || way.Reduced == 0 {
				t.Fatal(refusal, out, err, e.Codex.Sent())
			}
		}
		if out, err := o.Stop(context.Background(), OwnerStop{OperationID: "other", TaskID: id, DispatchID: "stale"}); out != nil || !errors.Is(err, task.ErrDispatch) || e.Codex.Sent() != 2 {
			t.Fatal(refusal, "stale dispatch", out, err)
		}
	}
}

// contested lets another call take the operation between the first claim and the next.
type contested struct {
	capability.HandoffLifetime
	claims int
}

func (c *contested) Claim(operationID string, caller capability.HandoffCaller) (func(), error) {
	if c.claims++; c.claims == 2 {
		if _, err := c.HandoffLifetime.Claim(operationID, caller); err != nil {
			return nil, err
		}
	}
	return c.HandoffLifetime.Claim(operationID, caller)
}

// Two calls carry one press. The other one may be sending the stop, so this one does
// not say that nothing was sent.
func TestAnOwnersStopTakenByAnotherCallBetweenItsWaysIsHeld(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Recheck = task.ErrIdentity
	d := e.d
	lifetime := &contested{HandoffLifetime: e.d.Lifetime}
	d.Lifetime = lifetime
	o, err := newOwner(d, (&handofffixture.OwnerWay{E: e.Engine}).StopsOnly())
	if err != nil {
		t.Fatal(err)
	}
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if out != nil || !errors.Is(err, capability.ErrHandoffHeld) || lifetime.claims != 2 || e.Codex.Sent() != 1 {
		t.Fatal(out, err, lifetime.claims)
	}
}

// A live route that passes is the way, and the other one is not asked for.
func TestTheOwnersStopTakesTheLiveRouteWhileItPasses(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := (&handofffixture.OwnerWay{E: e.Engine}).StopsOnly()
	if out, err := e.owner(way).Stop(context.Background(), pressing(id, "stop")); err != nil || !out.Receipt.CancelRequested || way.Reduced != 0 {
		t.Fatal(out, err, way.Reduced)
	}
}

// Whoever held the grant of the way that only stops could start, steer or go on
// with nothing over it.
func TestTheWayThatOnlyStopsStartsAndSteersNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Grant = *(&handofffixture.OwnerWay{E: e.Engine}).StopsOnly().Only
	if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "message")); out != nil || err == nil {
		t.Fatal("message", out, err)
	}
	e.Codex.End("op", task.Completed, "")
	if out, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "continue"))); out != nil || err == nil {
		t.Fatal("continue", out, err)
	}
	if out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("create")); out != nil || err == nil {
		t.Fatal("create", out, err)
	}
	if e.Codex.Sent() != 1 {
		t.Fatal("sent", e.Codex.Sent())
	}
}

func TestAnOwnersStopWithoutAWayStoresNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.switchedOff().owner(&handofffixture.OwnerWay{E: e.Engine, Gone: true})
	stored := e.Bytes()
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if out != nil || !errors.Is(err, task.ErrUnavailable) || errors.Is(err, task.ErrUnknown) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal(out, err)
	}
}

// A stop that is stored may have been sent: without a way it is not told as
// refused, and it is never sent again.
func TestAnOwnersStoredStopIsNeverToldAsRefusedNorSentAgain(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := &handofffixture.OwnerWay{E: e.Engine}
	o := e.owner(way)
	e.Codex.Lost = "turn"
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if err != nil || out.Receipt.State != task.Uncertain || out.Ended || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
	e.Codex.Lost = ""
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil || out.Receipt.State != task.Uncertain || e.Codex.Sent() != 2 {
		t.Fatal("asked twice", out, err)
	}
	way.Gone = true
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, task.ErrUnknown) || e.Codex.Sent() != 2 {
		t.Fatal(out, err)
	}
}

func TestAnOwnersStopKeepsTheProofsOfTheService(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.owner(&handofffixture.OwnerWay{E: e.Engine})
	for name, c := range map[string]struct {
		command OwnerStop
		want    error
	}{
		"no operation":    {OwnerStop{TaskID: id, DispatchID: "op"}, task.ErrInvalid},
		"no such task":    {pressing("t-000000000000000000000000", "stop"), task.ErrNotFound},
		"another's press": {pressing(id, "op"), task.ErrConflict},
	} {
		if out, err := o.Stop(context.Background(), c.command); out != nil || !errors.Is(err, c.want) || e.Codex.Sent() != 1 {
			t.Fatal(name, out, err)
		}
	}
	e.Grant.Capabilities.Cancel = false
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, task.ErrUnsupported) || e.Codex.Sent() != 1 {
		t.Fatal("a stop without the proof of an interrupt", out, err)
	}
}
