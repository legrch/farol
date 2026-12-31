package handoff

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// What an ended turn reported is read only when asked, over a client of its own,
// and a turn that cannot be read still answers its status.
func TestStatusReadsWhatAnEndedTurnReportedOnlyWhenAsked(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.Reported = &task.TurnEvidence{CommandCount: 2}
	asking := StatusQuery{TaskID: id, IncludeEvidence: true}
	asked := func() *StatusResult {
		t.Helper()
		out, err := e.call(handofffixture.Allowed).Status(context.Background(), asking)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if s := asked(); s.Evidence != nil || s.EvidenceState != evidenceTurnNotSeenEnded || len(e.Codex.Asked) != 0 {
		t.Fatal("a running turn was read", s)
	}
	e.Codex.End("op", task.Failed, "")
	if s := e.status(id); s.Row.Lifecycle != task.Failed || s.Evidence != nil || s.EvidenceState != "" || len(e.Codex.Asked) != 0 {
		t.Fatal("read without being asked", s)
	}
	before := len(e.Clients)
	s := asked()
	if s.Evidence == nil || s.EvidenceState != evidenceRead || s.Evidence.CommandCount != 2 || len(e.Codex.Asked) != 1 || e.Codex.Asked[0] != s.Reference {
		t.Fatal("not the ended turn's evidence", s, e.Codex.Asked)
	}
	if len(e.Clients) != before+1 || !e.Clients[before].Closed.Load() {
		t.Fatal("the read had no client of its own, or kept it", len(e.Clients)-before)
	}
	e.Codex.Reported = nil
	if s := asked(); s.Evidence != nil || s.EvidenceState != evidenceUnreadable || s.Row.Lifecycle != task.Failed || !s.Capabilities.Continue {
		t.Fatal("an unread turn", s)
	}
	// What was read is told only under a grant that still holds.
	e.Codex.Reported = &task.TurnEvidence{CommandCount: 2}
	e.Codex.Reading = func() { e.Recheck = task.ErrIdentity }
	if out, err := e.call(handofffixture.Allowed).Status(context.Background(), asking); err == nil {
		t.Fatal("told after the grant was withdrawn", out)
	}
}

func TestStatusTellsWhatTheTaskCanDoNow(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if s := e.status(id); s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{Message: true, Cancel: true}) || !s.MayNeedApproval || !s.Reference.Complete(task.Codex) {
		t.Fatal(s)
	}
	e.Grant.Control = false
	e.Grant.ApprovalPolicy = "never"
	if s := e.status(id); s.Capabilities != (task.Capabilities{}) || s.MayNeedApproval {
		t.Fatal("control without the right to it", s)
	}
	e.Grant.Control = true
	e.Codex.End("op", task.Failed, "")
	if s := e.status(id); s.Row.Lifecycle != task.Failed || s.Capabilities != (task.Capabilities{Continue: true}) {
		t.Fatal(s)
	}
}

// What is stored is not told as seen now.
func TestARunningTurnThatIsNotObservedSaysSo(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if s := e.status(id); !s.Observed {
		t.Fatal(s)
	}
	unseen := func(when string) {
		t.Helper()
		s := e.status(id)
		out, err := e.call(handofffixture.Allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"})
		if err != nil || s.Observed || out.Observed || s.Row.Lifecycle != task.Running || out.Lifecycle != task.Running {
			t.Fatal(when, s, out, err)
		}
	}
	e.Codex.Down = true
	unseen("Codex does not answer")
	e.Codex.Down = false
	if s := e.status(id); !s.Observed || !s.Capabilities.Message {
		t.Fatal("a failed observation cost the steering", s)
	}
	e.Codex.End("op", task.Completed, "done")
	release, err := e.d.Lifetime.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	unseen("another call observes")
	release()
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Completed {
		t.Fatal(s)
	}
}

// The turn goes on after its create has answered, and so does what it reports.
// A read of Codex ends with its call and lets the next one in. What it saw is
// stored all the same.
func TestAnObservationEndsWithItsCall(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.Hang = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		_, err := e.call(handofffixture.Allowed).Status(ctx, StatusQuery{TaskID: id})
		ended <- err
	}()
	<-e.Codex.Hang
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the read outlives its call")
	}
	e.Codex.Hang = nil
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Running {
		t.Fatal("the next call is held back", s)
	}
	ctx, cancel = context.WithCancel(context.Background())
	e.Codex.End("op", task.Completed, "done")
	e.Codex.Seen = cancel
	_, _ = e.call(handofffixture.Allowed).Status(ctx, StatusQuery{TaskID: id})
	e.Codex.Seen, e.Codex.Down = nil, true
	if s := e.status(id); s.Row.Lifecycle != task.Completed || !s.Capabilities.Continue {
		t.Fatal("what was seen is lost", s)
	}
	if out, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
		t.Fatal("a call that went cost the journal", out, err)
	}
}

// A turn that was recorded is settled by reading alone, in the same run too: the
// route its lost answer fenced still stores what is known.
func TestALostCreateIsSettledFromItsRecordedTurn(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		e.Codex.Lost = "recorded"
		out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
		if err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		if restarted {
			e = e.restart()
		}
		e.Codex.Lost, e.Codex.Down = "", true
		if s := e.status(out.TaskID); s.Row.Pending != task.Create {
			t.Fatal("settled without an observation", s)
		}
		e.Codex.Down = false
		if s := e.status(out.TaskID); s.Row.Pending != "" || s.Row.Lifecycle != task.Running || s.Row.DispatchID != "op" || s.Capabilities != (task.Capabilities{Cancel: true}) {
			t.Fatal(s)
		}
		if again := e.created("op"); again != out.TaskID || e.Codex.Sent() != 1 {
			t.Fatal("sent again", e.Codex.Sent())
		}
		if stop, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(out.TaskID, "op", "stop")); err != nil || !stop.Receipt.CancelRequested {
			t.Fatal("a settled task cannot be stopped", stop, err)
		}
	}
}

// The thread is recorded before a turn is asked for in it, so no thread means
// that there is no worker, and the folder is free.
func TestACreateWithoutAThreadStartedNoWorker(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		e.Codex.Lost = "start"
		out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
		if err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		if restarted {
			e = e.restart()
		}
		e.Codex.Lost = ""
		e.created("second")
		if s := e.status(out.TaskID); s.Row.Lifecycle != task.Refused || s.Row.Pending != "" {
			t.Fatal(s)
		}
		if again, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op")); err != nil || again.Receipt != (task.Receipt{State: task.Rejected, Code: task.NotStarted}) || e.Codex.Sent() != 2 {
			t.Fatal("the refused create ran", again, err)
		}
	}
}

// The answer to a turn/start was lost, so the thread is read for the turn. Only
// one that carries the ID of the send is taken. That none is there yet is no
// answer: the operation stays unknown, is never sent again and keeps the folder.
func TestALostTurnIsLookedForInItsThread(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		for name, found := range map[string]bool{"turn": true, "thread": false, "a turn of the owner": false} {
			for _, restarted := range []bool{false, true} {
				e := start(t)
				dispatch, unsettled, id := "", task.Unknown, e.TaskID("op")
				if action == task.Continue {
					dispatch, unsettled, id = "before", task.Completed, e.created("before")
					e.Codex.End("before", task.Completed, "")
				}
				if e.Codex.Lost = name; !found {
					e.Codex.Lost = "thread"
				}
				send := func() (task.Receipt, error) {
					if action == task.Create {
						out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op"))
						if err != nil {
							return task.Receipt{}, err
						}
						return out.Receipt, nil
					}
					out, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "before", "op")))
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
				if receipt, err := send(); err != nil || receipt.State != task.Uncertain {
					t.Fatal(action, name, receipt, err)
				}
				e.Codex.Lost = ""
				if name == "a turn of the owner" {
					e.Codex.Starts(task.Reference{ThreadID: "thread-" + id, TurnID: "another"}, "")
				}
				if restarted {
					e = e.restart()
				}
				sent := e.Codex.Sent()
				for range 2 {
					s := e.status(id)
					if found && (s.Row.Lifecycle != task.Running || s.Row.Pending != "" || s.Row.DispatchID != "op" || !s.Observed) ||
						!found && (s.Row.Lifecycle != unsettled || s.Row.Pending != action || s.Row.DispatchID != dispatch || s.Observed || s.Capabilities != (task.Capabilities{})) {
						t.Fatal(action, name, restarted, s)
					}
				}
				if receipt, err := send(); err != nil || (receipt.State == task.Known) != found || !found && receipt.State != task.Uncertain {
					t.Fatal(action, name, restarted, receipt, err)
				}
				if _, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.Codex.Sent() != sent {
					t.Fatal(action, name, restarted, "sent again, or the folder was given away", err)
				}
			}
		}
	}
}

// A client connects once. One that lost its connection answers no read any more,
// so it is replaced, also while a lost turn is looked for: the turn runs, and must
// be seen and stopped.
func TestALostTurnIsLookedForOverANewClient(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		for _, restarted := range []bool{false, true} {
			e := start(t)
			id := e.created("before")
			e.Codex.End("before", task.Completed, "")
			e.status(id) // The reading client is connected.
			e.Codex.Lost = "turn"
			if action == task.Create {
				id = e.TaskID("op")
				if out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating("op")); err != nil || out.Receipt.State != task.Uncertain {
					t.Fatal(out, err)
				}
			} else if out, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "before", "op"))); err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal(out, err)
			}
			e.Codex.Lost = ""
			for _, client := range e.Clients {
				client.Severed.Store(true)
			}
			if restarted {
				e = e.restart()
				e.Codex.Down = true
				if s := e.status(id); s.Row.Pending != action || s.Observed {
					t.Fatal("settled without a reading", s)
				}
				e.Codex.Down = false
			}
			if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != task.Running || !s.Observed {
				t.Fatal(action, restarted, "the turn is not found", s)
			}
			if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested {
				t.Fatal(action, restarted, out, err)
			}
		}
	}
}

func TestALostStopIsSettledOnlyByTheEndOfItsTurn(t *testing.T) {
	// A turn that ended otherwise says nothing of the stop: Codex may have taken it.
	for end, want := range map[task.Lifecycle]task.ReceiptState{task.Interrupted: task.Known, task.Completed: task.Uncertain, task.Failed: task.Uncertain} {
		e := start(t)
		id := e.created("op")
		e.Codex.Lost = "turn"
		if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Requested || out.Ended || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		if s := e.status(id); s.Row.Pending != task.Cancel || s.Row.Lifecycle != task.Running {
			t.Fatal("a running turn settled its stop", s)
		}
		e.Codex.End("op", end, "")
		if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != end || s.Row.CancelRequested != (want == task.Known) {
			t.Fatal(end, s)
		}
		op, err := e.call(handofffixture.Allowed).Operation(context.Background(), OperationQuery{OperationID: "stop"})
		if err != nil || op.Receipt.State != want || want == task.Uncertain && op.Receipt != neverKnown || op.Action != task.Cancel || e.Codex.Sent() != 2 {
			t.Fatal(end, op, err)
		}
		if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Ended || out.Receipt != op.Receipt || e.Codex.Sent() != 2 {
			t.Fatal(end, "the end is not told", out, err)
		}
	}
}

func TestARecordedAcknowledgementSettlesAControl(t *testing.T) {
	for _, action := range []task.Action{task.Message, task.Cancel} {
		e := start(t)
		id := e.created("op")
		e.Codex.Lost = "recorded"
		if action == task.Message {
			if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "control")); err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal(out, err)
			}
		} else if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "control")); err != nil || !out.Receipt.CancelRequested {
			t.Fatal("the look after the stop was not told", out, err)
		}
		s := e.status(id)
		op, err := e.call(handofffixture.Allowed).Operation(context.Background(), OperationQuery{OperationID: "control"})
		if err != nil || op.Receipt.State != task.Known || s.Row.Pending != "" || s.Row.CancelRequested != (action == task.Cancel) {
			t.Fatal(action, s, op, err)
		}
	}
}

// A turn gives back the ID of each message it took, so a lost answer is learned
// while the turn runs and after it ended. Nothing is sent again.
func TestALostMessageIsKnownWhereItsTurnShowsIt(t *testing.T) {
	for _, ended := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		e.Codex.Lost = "turn"
		if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		e.Codex.Lost = ""
		if ended {
			e.Codex.End("op", task.Completed, "done")
		}
		if s := e.status(id); s.Row.Pending != "" || !s.Observed {
			t.Fatal(ended, s)
		}
		out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer"))
		if err != nil || out.Receipt.State != task.Known || e.Codex.Sent() != 2 {
			t.Fatal(ended, out, err)
		}
	}
}

// A history that could not be read, or was cut short, settles nothing: the next
// reading may still show the message. A running turn can be stopped beside it.
func TestAnUnreadHistoryNeverEndsALostMessage(t *testing.T) {
	for lost, want := range map[string]task.ReceiptState{"turn": task.Known, "start": task.Uncertain} {
		e := start(t)
		id := e.created("op")
		e.Codex.Lost = lost
		if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		e.Codex.Lost, e.Codex.Unread = "", true
		e.Codex.End("op", task.Completed, "done")
		stored := e.Bytes()
		if s := e.status(id); s.Row.Pending != task.Message || s.Observed {
			t.Fatal(lost, "an unread history settled it", s)
		}
		if !bytes.Equal(stored, e.Bytes()) {
			t.Fatal(lost, "an unread history changed the journal")
		}
		e.Codex.Unread = false
		if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != task.Completed {
			t.Fatal(lost, s)
		}
		op, err := e.call(handofffixture.Allowed).Operation(context.Background(), OperationQuery{OperationID: "steer"})
		if err != nil || op.Receipt.State != want || e.Codex.Sent() != 2 {
			t.Fatal(lost, op, err)
		}
	}
	e := start(t)
	id := e.created("op")
	e.Codex.Lost = "turn"
	if _, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.Codex.Lost, e.Codex.Unread = "", true
	if out, err := e.call(handofffixture.Allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested {
		t.Fatal("an unread history held back a stop", out, err)
	}
}

// Whether a message arrived is never known where the turn does not show it, or
// gives no ID back. Its turn is over: it holds neither the task nor the folder.
func TestALostMessageEndsWithItsTurn(t *testing.T) {
	for _, unnamed := range []bool{false, true} {
		lostMessageEnds(t, unnamed)
	}
}

func lostMessageEnds(t *testing.T, unnamed bool) {
	e := start(t)
	id := e.created("op")
	if e.Codex.Lost, e.Codex.Unnamed = "start", unnamed; unnamed {
		e.Codex.Lost = "turn"
	}
	if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	e.Codex.Lost = ""
	e.Codex.End("op", task.Completed, "done")
	e.created("second")
	if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != task.Completed {
		t.Fatal(s)
	}
	if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt != neverKnown || e.Codex.Sent() != 3 {
		t.Fatal("an unknown message was told as known, or sent again", out, err)
	}
}

// It is stored as a refusal, for the journal knows no other settled form without
// evidence. Whoever reads it, by whatever way, is told that it is unknown.
func TestNoReaderTakesANeverKnownEffectForARefusal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.Lost = "start" // The turn's history never shows it.
	if _, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.Codex.Lost = ""
	e.Codex.End("op", task.Completed, "")
	if s := e.status(id); s.Row.Pending != "" {
		t.Fatal(s)
	}
	if !bytes.Contains(e.Bytes(), []byte(`"State":"refused","Code":"TASK_OUTCOME_NEVER_KNOWN"`)) {
		t.Fatal("the stored form changed")
	}
	for _, restarted := range []bool{false, true} {
		if restarted {
			e = e.restart()
		}
		told := map[string]task.Receipt{}
		stored, err := e.Store.Lookup(context.Background(), "steer")
		if err != nil {
			t.Fatal(err)
		}
		told["journal"] = stored.Receipt
		now, err := e.Store.Read(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		again, err := e.Store.Admit(context.Background(), stored.Intent, now.Revision, now.Task)
		if err != nil || again.Claimed {
			t.Fatal(again, err)
		}
		told["journal, asked to store it again"] = again.Operation.Receipt
		rows, err := e.Store.List(context.Background())
		if err != nil || len(rows) != 1 || rows[0].Pending != "" || rows[0].Snapshot.Pending != "" {
			t.Fatal("the list still waits for it", rows, err)
		}
		owner, err := taskrepo.New(e.Store, id)
		if err != nil {
			t.Fatal(err)
		}
		a := stored.Intent.Admission
		route, err := owner.Select(task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID})
		if err != nil {
			t.Fatal(err)
		}
		for name, read := range map[string]func(context.Context, string) (*repo.Operation, error){"route": route.Lookup, "route, retained": route.LookupRetained} {
			op, err := read(context.Background(), "steer")
			if err != nil {
				t.Fatal(name, err)
			}
			told[name] = op.Receipt
		}
		grant, err := e.Current(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		tasks, err := handofffixture.Turns(t).Build(route, &handofffixture.CodexClient{}, grant.Authority, false)
		if err != nil {
			t.Fatal(err)
		}
		read, err := route.Lookup(context.Background(), "steer")
		if err != nil {
			t.Fatal(err)
		}
		told["Task service"] = read.Receipt
		repeat, err := tasks.Apply(context.Background(), capability.HandoffEffect{Action: task.Message, OperationID: "steer", TaskID: id, Message: "and this", DispatchID: "op"})
		if err != nil {
			t.Fatal(err)
		}
		told["Task service, repeated"] = repeat
		op, err := e.call(handofffixture.Allowed).Operation(context.Background(), OperationQuery{OperationID: "steer"})
		if err != nil {
			t.Fatal(err)
		}
		told["operation"] = op.Receipt
		message, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer"))
		if err != nil {
			t.Fatal(err)
		}
		told["message, repeated"] = message.Receipt
		for reader, receipt := range told {
			if receipt != neverKnown {
				t.Error(restarted, reader, receipt)
			}
		}
		if e.Codex.Sent() != 2 {
			t.Fatal("sent again")
		}
	}
}

func TestRunningObservationsKeepTheJournalRevision(t *testing.T) {
	e := start(t)
	id := e.created("op")
	before, err := e.Store.Read(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s := e.status(id)
		if !s.Observed || s.Row.Revision != before.Revision || !s.Capabilities.Message {
			t.Fatal(s)
		}
	}
}

func TestTheEventsOfARunningTurnDoNotCostItsControl(t *testing.T) {
	e := start(t)
	id := e.created("op")
	op, err := e.Store.Lookup(context.Background(), "op")
	if err != nil || len(op.Events.Events) != 1 {
		t.Fatal("the event is not stored", op, err)
	}
	if s := e.status(id); !s.Capabilities.Message || e.Clients[0].Closed.Load() {
		t.Fatal("an event ended the control of its turn", s)
	}
}

func TestCollectStopsWithTheProfileAndReopensWithoutSending(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.Hang = make(chan struct{}, 1)
	c := collecting(t, e, &slotted{})
	ctx := context.Background()
	if _, err := c.List(ctx, ListQuery{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.Codex.Hang:
	case <-time.After(5 * time.Second):
		t.Fatal("no observation on opening")
	}
	answers := make(chan *StatusResult, 2)
	for range cap(answers) {
		go func() {
			reader := c.over((&slotted{}).slot())
			s, err := reader.Status(ctx, StatusQuery{TaskID: id})
			if err != nil {
				t.Error(err)
			}
			answers <- s
		}()
	}
	for range cap(answers) {
		if s := <-answers; s == nil || s.Observed || s.Row.Lifecycle != task.Running {
			t.Error("status competed with the collector", s)
		}
	}
	if err := c.run.Retire(ctx); err != nil {
		t.Fatal(err)
	}
	e.Codex.Hang = nil
	e.Codex.End("op", task.Completed, "while stopped")
	e = e.restart()
	c = collecting(t, e, &slotted{})
	if _, err := c.List(ctx, ListQuery{}); err != nil {
		t.Fatal(err)
	}
	e.Answered("while stopped")
}
