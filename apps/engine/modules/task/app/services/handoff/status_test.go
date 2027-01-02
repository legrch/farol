package handoff

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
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
	asking := ReadHandoffStatusCommand{
		TaskID:          id,
		IncludeEvidence: true,
	}
	asked := func() *ReadHandoffStatusResult {
		t.Helper()
		out, err := e.call(handofffixture.Allowed).ReadHandoffStatus(context.Background(), asking)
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
	e.Codex.Reading = func() { e.Recheck = domain.ErrIdentity }
	if out, err := e.call(handofffixture.Allowed).ReadHandoffStatus(context.Background(), asking); err == nil {
		t.Fatal("told after the grant was withdrawn", out)
	}
}

func TestStatusTellsWhatTheTaskCanDoNow(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if s := e.status(id); s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{
		Message: true,
		Cancel:  true,
	}) || !s.MayNeedApproval || !s.Reference.Complete(task.Codex) {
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
		out, err := e.call(handofffixture.Allowed).ReadHandoffResult(context.Background(), ReadHandoffResultCommand{
			TaskID:     id,
			DispatchID: "op",
		})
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
	release, err := e.Served.Hold(context.Background())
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
		_, err := e.call(handofffixture.Allowed).ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id})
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
	_, _ = e.call(handofffixture.Allowed).ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id})
	e.Codex.Seen, e.Codex.Down = nil, true
	if s := e.status(id); s.Row.Lifecycle != task.Completed || !s.Capabilities.Continue {
		t.Fatal("what was seen is lost", s)
	}
	if out, err := e.call(handofffixture.Allowed).ContinueHandoff(context.Background(), ContinueHandoffCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
		t.Fatal("a call that went cost the journal", out, err)
	}
}

// A turn that was recorded is settled by reading alone, in the same run too: the
// route its lost answer fenced still stores what is known.
func TestALostCreateIsSettledFromItsRecordedTurn(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		e.Codex.Lost = "recorded"
		out, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("op"))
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
		if stop, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(out.TaskID, "op", "stop")); err != nil || !stop.Receipt.CancelRequested {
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
		out, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("op"))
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
		if again, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("op")); err != nil || again.Receipt != (task.Receipt{
			State: task.Rejected,
			Code:  task.NotStarted,
		}) || e.Codex.Sent() != 2 {
			t.Fatal("the refused create ran", again, err)
		}
	}
}

// The answer to a turn/start was lost, so the thread is read for the turn. Only
// one that carries the ID of the send is taken. That none is there yet is no
// answer: the operation stays unknown, is never sent again and keeps the folder.
func TestALostTurnIsLookedForInItsThread(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		for name, found := range map[string]bool{
			"turn":                true,
			"thread":              false,
			"a turn of the owner": false,
		} {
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
						out, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("op"))
						if err != nil {
							return task.Receipt{}, err
						}
						return out.Receipt, nil
					}
					out, err := e.call(handofffixture.Allowed).ContinueHandoff(context.Background(), ContinueHandoffCommand(following(id, "before", "op")))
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
					e.Codex.Starts(task.Reference{
						ThreadID: "thread-" + id,
						TurnID:   "another",
					}, "")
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
				if _, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("second")); !errors.Is(err, domain.ErrBusy) || e.Codex.Sent() != sent {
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
				if out, err := e.call(handofffixture.Allowed).CreateHandoff(context.Background(), creating("op")); err != nil || out.Receipt.State != task.Uncertain {
					t.Fatal(out, err)
				}
			} else if out, err := e.call(handofffixture.Allowed).ContinueHandoff(context.Background(), ContinueHandoffCommand(following(id, "before", "op"))); err != nil || out.Receipt.State != task.Uncertain {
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
			if out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested {
				t.Fatal(action, restarted, out, err)
			}
		}
	}
}

func TestALostStopIsSettledOnlyByTheEndOfItsTurn(t *testing.T) {
	// A turn that ended otherwise says nothing of the stop: Codex may have taken it.
	for end, want := range map[task.Lifecycle]task.ReceiptState{
		task.Interrupted: task.Known,
		task.Completed:   task.Uncertain,
		task.Failed:      task.Uncertain,
	} {
		e := start(t)
		id := e.created("op")
		e.Codex.Lost = "turn"
		if out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Requested || out.Ended || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		if s := e.status(id); s.Row.Pending != task.Cancel || s.Row.Lifecycle != task.Running {
			t.Fatal("a running turn settled its stop", s)
		}
		e.Codex.End("op", end, "")
		if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != end || s.Row.CancelRequested != (want == task.Known) {
			t.Fatal(end, s)
		}
		op, err := e.call(handofffixture.Allowed).ReadOperation(context.Background(), ReadOperationQuery{OperationID: "stop"})
		if err != nil || op.Receipt.State != want || want == task.Uncertain && op.Receipt != neverKnown || op.Action != task.Cancel || e.Codex.Sent() != 2 {
			t.Fatal(end, op, err)
		}
		if out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Ended || out.Receipt != op.Receipt || e.Codex.Sent() != 2 {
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
			if out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "control")); err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal(out, err)
			}
		} else if out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "control")); err != nil || !out.Receipt.CancelRequested {
			t.Fatal("the look after the stop was not told", out, err)
		}
		s := e.status(id)
		op, err := e.call(handofffixture.Allowed).ReadOperation(context.Background(), ReadOperationQuery{OperationID: "control"})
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
		if out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		e.Codex.Lost = ""
		if ended {
			e.Codex.End("op", task.Completed, "done")
		}
		if s := e.status(id); s.Row.Pending != "" || !s.Observed {
			t.Fatal(ended, s)
		}
		out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer"))
		if err != nil || out.Receipt.State != task.Known || e.Codex.Sent() != 2 {
			t.Fatal(ended, out, err)
		}
	}
}

// A history that could not be read, or was cut short, settles nothing: the next
// reading may still show the message. A running turn can be stopped beside it.
func TestAnUnreadHistoryNeverEndsALostMessage(t *testing.T) {
	for lost, want := range map[string]task.ReceiptState{
		"turn":  task.Known,
		"start": task.Uncertain,
	} {
		e := start(t)
		id := e.created("op")
		e.Codex.Lost = lost
		if out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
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
		op, err := e.call(handofffixture.Allowed).ReadOperation(context.Background(), ReadOperationQuery{OperationID: "steer"})
		if err != nil || op.Receipt.State != want || e.Codex.Sent() != 2 {
			t.Fatal(lost, op, err)
		}
	}
	e := start(t)
	id := e.created("op")
	e.Codex.Lost = "turn"
	if _, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.Codex.Lost, e.Codex.Unread = "", true
	if out, err := e.call(handofffixture.Allowed).StopHandoff(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested {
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
	if out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	e.Codex.Lost = ""
	e.Codex.End("op", task.Completed, "done")
	e.created("second")
	if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != task.Completed {
		t.Fatal(s)
	}
	if out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt != neverKnown || e.Codex.Sent() != 3 {
		t.Fatal("an unknown message was told as known, or sent again", out, err)
	}
}

// It is stored as a refusal, for the journal knows no other settled form without
// evidence. Whoever reads it, by whatever way, is told that it is unknown.
func TestNoReaderTakesANeverKnownEffectForARefusal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.Lost = "start" // The turn's history never shows it.
	if _, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer")); err != nil {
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
		stored, err := e.Store.FindOperation(context.Background(), "steer")
		if err != nil {
			t.Fatal(err)
		}
		told["journal"] = stored.Receipt
		now, err := e.Store.FindTask(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		again, err := e.Store.AdmitTask(context.Background(), repoport.AdmitTaskParams{
			Intent:   stored.Intent,
			Revision: now.Revision,
			Prepared: now.Task,
		})
		if err != nil || again.Claimed {
			t.Fatal(again, err)
		}
		told["journal, asked to store it again"] = again.Operation.Receipt
		rows, err := e.Store.ListTasks(context.Background())
		if err != nil || len(rows) != 1 || rows[0].Pending != "" || rows[0].Snapshot.Pending != "" {
			t.Fatal("the list still waits for it", rows, err)
		}
		owner, err := admissioncap.New(e.Store, id, &taskrepo.Standing{})
		if err != nil {
			t.Fatal(err)
		}
		a := stored.Intent.Admission
		route, err := owner.Select(task.CurrentBinding{
			OwnerID:       a.OwnerID,
			SessionID:     a.SessionID,
			TaskID:        a.TaskID,
			TaskEpoch:     a.TaskEpoch,
			ParticipantID: a.ParticipantID,
			TurnID:        a.TurnID,
		})
		if err != nil {
			t.Fatal(err)
		}
		routed, err := route.FindOperation(context.Background(), "steer")
		if err != nil {
			t.Fatal(err)
		}
		told["route"] = routed.Receipt
		grant, err := e.Current(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		tasks, err := handofffixture.Turns(t).Build(capabilityport.BuildParams{
			Route:     route,
			Over:      &handofffixture.CodexClient{},
			Authority: grant.Authority,
			Effects:   false,
		})
		if err != nil {
			t.Fatal(err)
		}
		read, err := route.FindOperation(context.Background(), "steer")
		if err != nil {
			t.Fatal(err)
		}
		told["Task service"] = read.Receipt
		repeat, err := tasks.Apply(context.Background(), capabilityport.HandoffEffect{
			Action:      task.Message,
			OperationID: "steer",
			TaskID:      id,
			Message:     "and this",
			DispatchID:  "op",
		})
		if err != nil {
			t.Fatal(err)
		}
		told["Task service, repeated"] = repeat
		op, err := e.call(handofffixture.Allowed).ReadOperation(context.Background(), ReadOperationQuery{OperationID: "steer"})
		if err != nil {
			t.Fatal(err)
		}
		told["operation"] = op.Receipt
		message, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer"))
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
	before, err := e.Store.FindTask(context.Background(), id)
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
	op, err := e.Store.FindOperation(context.Background(), "op")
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
	if _, err := c.ListHandoffs(ctx, ListHandoffsQuery{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.Codex.Hang:
	case <-time.After(5 * time.Second):
		t.Fatal("no observation on opening")
	}
	answers := make(chan *ReadHandoffStatusResult, 2)
	for range cap(answers) {
		go func() {
			reader := c.over((&slotted{}).slot())
			s, err := reader.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id})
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
	if _, err := c.ListHandoffs(ctx, ListHandoffsQuery{}); err != nil {
		t.Fatal(err)
	}
	e.Answered("while stopped")
}

func TestOnlyAnUnsettledRowOrEvidenceAsksForACodex(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.Ways()
	ctx := context.Background()
	call := e.call(handofffixture.Allowed)
	// Running: once, with a start allowed, before the turnstile.
	if s := e.status(id); !s.Observed || !slices.Equal(w.Begins, []bool{true}) || !slices.Equal(w.Free, []bool{true}) {
		t.Fatal(s, w.Begins, w.Free)
	}
	e.Codex.End("op", task.Completed, "done")
	e.status(id)
	asked := w.Looks()
	// Ended: a result asks nothing, and so does a status that offers nothing.
	if out, err := call.ReadHandoffResult(ctx, ReadHandoffResultCommand{
		TaskID:     id,
		DispatchID: "op",
	}); err != nil || out.Text != "done" || !out.Observed || w.Looks() != asked {
		t.Fatal(out, err, w.Looks())
	}
	e.rights.Control = false
	s, err := e.call(handofffixture.Allowed).ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id})
	if err != nil || !s.Observed || w.Looks() != asked {
		t.Fatal(s, err, w.Looks())
	}
	if _, err := e.call(handofffixture.Allowed).ReadHandoffStatus(ctx, ReadHandoffStatusCommand{
		TaskID:          id,
		IncludeEvidence: true,
	}); err != nil || w.Looks() != asked+1 {
		t.Fatal(err, w.Looks())
	}
	// A launch that may control asks once, to tell whether it can be continued.
	e.rights.Control = true
	if s, err := e.call(handofffixture.Allowed).ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id}); err != nil || !s.Observed || !s.Capabilities.Continue || w.Looks() != asked+2 {
		t.Fatal(s, err, w.Looks())
	}
}

func TestWithoutACodexTheStoredRowAnswers(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.Ways()
	w.Missing = func(task.Binding) error { return &domain.CodexFailure{Code: codex.DaemonUnavailable} }
	before := len(e.Clients)
	s := e.status(id)
	if s.Observed || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) || !s.MayNeedApproval || len(e.Clients) != before {
		t.Fatal(s)
	}
	if out, err := e.call(handofffixture.Allowed).ReadHandoffResult(context.Background(), ReadHandoffResultCommand{
		TaskID:     id,
		DispatchID: "op",
	}); err != nil || out.Observed || out.Lifecycle != task.Running {
		t.Fatal(out, err)
	}
}

// The route takes every action, and only the run's right to control offers one.
func TestAStatusWithoutTheRightToControlOffersNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if s := e.status(id); !s.Capabilities.Message || !s.Capabilities.Cancel {
		t.Fatal(s)
	}
	e.rights.Control = false
	if s := e.status(id); !s.Observed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
}

// Changes go over the saved route while it covers the row, and else over an
// agent's grant, so a status offers what that grant proves, and it is admitted.
func TestEveryOfferedActionIsAdmittedByAChange(t *testing.T) {
	e := start(t)
	id := e.created("op")
	saved := e.Grant
	ctx := context.Background()
	call := e.call(handofffixture.Allowed)
	w := e.Ways()
	offers := func(when string, want task.Capabilities) {
		t.Helper()
		if s := e.status(id); s.Capabilities != want {
			t.Fatal(when, s.Capabilities)
		}
	}
	// The agent's grant proves every action.
	offers("route absent", task.Capabilities{
		Message: true,
		Cancel:  true,
	})
	if s := e.status(id); !s.Observed || w.Looks() == 0 {
		t.Fatal(s, w.Looks())
	}
	e.Published = nil
	other := saved.Selection.(handofffixture.Selection)
	other.Bound.ProjectID = "another"
	e.Grant.Selection = other
	offers("route of another project", task.Capabilities{
		Message: true,
		Cancel:  true,
	})
	e.Grant.Selection = saved.Selection

	e.Grant.Capabilities = task.Capabilities{Message: true}
	offers("route that only steers", task.Capabilities{Message: true})
	if _, err := call.StopHandoff(ctx, stopping(id, "op", "refused")); err != domain.ErrUnsupported {
		t.Fatal("a stop that was not offered", err)
	}
	e.Grant.Capabilities = saved.Capabilities

	offers("running", task.Capabilities{
		Message: true,
		Cancel:  true,
	})
	if _, err := call.SendMessage(ctx, following(id, "op", "steer")); err != nil {
		t.Fatal("the offered message", err)
	}
	if _, err := call.StopHandoff(ctx, stopping(id, "op", "stop")); err != nil {
		t.Fatal("the offered stop", err)
	}
	e.Codex.End("op", task.Interrupted, "")
	e.status(id)
	offers("ended", task.Capabilities{Continue: true})
	if out, err := call.ContinueHandoff(ctx, ContinueHandoffCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
		t.Fatal("the offered continue", out, err)
	}
}

// The offers are asked after the evidence, so a route that goes during it offers
// nothing, and neither does a look that it spends: the rest of the time is kept to
// tell the stored row.
func TestOffersAreAskedAfterTheEvidence(t *testing.T) {
	for name, c := range map[string]struct {
		during func(*engine, context.CancelFunc)
		want   task.Capabilities
	}{
		"route withdrawn": {func(e *engine, _ context.CancelFunc) { e.Published = domain.ErrUnavailable }, task.Capabilities{}},
		"time spent":      {func(_ *engine, spend context.CancelFunc) { spend() }, task.Capabilities{}},
	} {
		e := start(t)
		id := e.created("op")
		e.Codex.End("op", task.Completed, "done")
		e.status(id)
		e.Codex.Reported = &task.TurnEvidence{CommandCount: 1}
		_, over := e.shared()
		e.Codex.Reading = func() { c.during(e, *over) }
		out, err := e.call(handofffixture.Allowed).ReadHandoffStatus(context.Background(), ReadHandoffStatusCommand{
			TaskID:          id,
			IncludeEvidence: true,
		})
		if err != nil || out.Capabilities != c.want || len(e.Codex.Asked) != 1 {
			t.Fatal(name, out, err)
		}
	}
}

// A turn's own policy is not stored: only the saved route of the row, where it
// asks nobody, says that a running turn waits for nobody.
func TestMayNeedApprovalFollowsTheSavedRouteOfTheRow(t *testing.T) {
	e := start(t)
	id := e.created("op")
	saved := e.Grant
	told := func(when string, mayAsk bool) *ReadHandoffStatusResult {
		t.Helper()
		s := e.status(id)
		if s.Row.Lifecycle != task.Running || s.MayNeedApproval != mayAsk {
			t.Fatal(when, s.MayNeedApproval)
		}
		return s
	}
	told("route", true)
	e.Grant.ApprovalPolicy = "never"
	told("route that asks nobody", false)
	_, over := e.shared()
	e.Codex.Seen = func() { (*over)() }
	for _, policy := range []string{"never", saved.ApprovalPolicy} {
		e.Grant.ApprovalPolicy = policy
		if s := told("look that ran out "+policy, true); s.Observed || s.Capabilities != (task.Capabilities{}) {
			t.Fatal(s)
		}
	}
	e.Codex.Seen = nil
	// Agents that read every folder stand behind the route from here on.
	e.Ways()
	e.Published = nil
	other := saved.Selection.(handofffixture.Selection)
	other.Bound.Model = "another"
	e.Grant.ApprovalPolicy, e.Grant.Selection = "never", other
	told("route of another binding", true)
	e.Published, e.Grant.Selection = domain.ErrUnavailable, saved.Selection
	told("route lost", true)
}

func TestTheSavedRouteIsAskedFirst(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.Ways()
	e.Published = nil
	if s := e.status(id); !s.Observed || !s.MayNeedApproval || w.Looks() != 0 {
		t.Fatal(s, w.Looks())
	}
}

// shared gives every look a context that the test ends, and keeps the time it
// was asked to end at.
func (e *engine) shared() (end *time.Time, over *context.CancelFunc) {
	end, over = new(time.Time), new(context.CancelFunc)
	e.within = func(ctx context.Context, at time.Time) (context.Context, context.CancelFunc) {
		looking, cancel := context.WithCancel(ctx)
		*end, *over = at, cancel
		return looking, cancel
	}
	return end, over
}

func TestAPreparationThatOutlivesItsShareGivesTheStoredRow(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.Ways()
	w.Slow = true
	// The share of the look is shortened, and what it was asked for is kept.
	var end time.Time
	e.within = func(ctx context.Context, at time.Time) (context.Context, context.CancelFunc) {
		end = at
		return context.WithTimeout(ctx, 50*time.Millisecond)
	}
	s := e.status(id)
	if w.Outlived || s.Observed || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) || !end.Equal(e.Now().Add(12*time.Second)) {
		t.Fatal(w.Outlived, s, end)
	}
	if out, err := e.call(handofffixture.Allowed).ReadHandoffResult(context.Background(), ReadHandoffResultCommand{
		TaskID:     id,
		DispatchID: "op",
	}); err != nil || w.Outlived || out.Observed || out.Lifecycle != task.Running {
		t.Fatal(out, err, w.Outlived)
	}
}

// A saved route that is waited for takes only the share of the look: the stored
// row is told before the caller's own time is over.
func TestARouteThatIsWaitedForGivesTheStoredRow(t *testing.T) {
	for _, control := range []bool{true, false} {
		e := start(t)
		id := e.created("op")
		e.Ways()
		e.Saved.HandoffGrants = stagedGrants(nil)
		e.rights.Control = control
		e.within = func(ctx context.Context, _ time.Time) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, 50*time.Millisecond)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		out, err := e.call(handofffixture.Allowed).ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id})
		if err != nil || ctx.Err() != nil || out.Row.Lifecycle != task.Running || out.Observed || out.Capabilities != (task.Capabilities{}) || !out.MayNeedApproval {
			t.Error(control, out, err, ctx.Err())
		}
		cancel()
	}
}

// Without the saved route nothing is offered, also where the agent's grant came in
// the time of the look.
func TestAGrantThatComesAfterTheLookOffersNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.Ways()
	_, over := e.shared()
	w.Missing = func(task.Binding) error {
		(*over)()
		return nil
	}
	if s := e.status(id); s.Observed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
}

// What the look stored before its time was over is told.
func TestALookThatEndsBehindTheTurnstileAnswersTheRowAsStoredThen(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.End("op", task.Completed, "done")
	e.Ways()
	_, over := e.shared()
	e.Codex.Seen = func() { (*over)() }
	s := e.status(id)
	if s.Row.Lifecycle != task.Completed || !s.Observed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
}

func TestACallerThatLeftDuringTheLookIsToldNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.Ways()
	ctx, leave := context.WithCancel(context.Background())
	w.Missing = func(task.Binding) error {
		leave()
		return domain.ErrUnavailable
	}
	if out, err := e.call(handofffixture.Allowed).ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id}); out != nil || err != domain.ErrUnavailable {
		t.Fatal(out, err)
	}
}

type due struct {
	context.Context
	at time.Time
}

func (d due) Deadline() (time.Time, bool) { return d.at, true }

func TestALookLeavesTheCallerTimeToAnswer(t *testing.T) {
	e := start(t)
	end, _ := e.shared()
	for given, want := range map[time.Duration]time.Duration{
		time.Minute:     12 * time.Second,
		5 * time.Second: 3 * time.Second,
	} {
		_, cancel := e.call(handofffixture.Allowed).looking(due{context.Background(), e.Now().Add(given)})
		cancel()
		if !end.Equal(e.Now().Add(want)) {
			t.Fatal(given, *end)
		}
	}
}

func TestALaunchThatMayOnlySeeStartsNoServer(t *testing.T) {
	for rights, begin := range map[task.HandoffRights]bool{
		{See: true}: false,
		{
			See:    true,
			Create: true,
		}: true,
		{
			See:     true,
			Control: true,
		}: true,
	} {
		e := start(t)
		id := e.created("op")
		w := e.Ways()
		e.rights = rights
		e.status(id)
		if !slices.Equal(w.Begins, []bool{begin}) {
			t.Fatal(rights, w.Begins)
		}
	}
}

type stagedGrants chan capabilityport.HandoffGrant

func (g stagedGrants) Current(ctx context.Context) (*capabilityport.HandoffGrant, error) {
	select {
	case grant := <-g:
		return &grant, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// No saved route: what a status offers is that of the task's own project.
func TestAStatusOffersTheControlsOfTheTasksOwnProject(t *testing.T) {
	e := start(t)
	id := e.created("op")
	w := e.Ways()
	if s := e.status(id); s.Capabilities != (task.Capabilities{
		Message: true,
		Cancel:  true,
	}) {
		t.Fatal("running", s.Capabilities)
	}
	e.Codex.End("op", task.Completed, "done")
	e.status(id)
	if s := e.status(id); s.Capabilities != (task.Capabilities{Continue: true}) {
		t.Fatal("ended", s.Capabilities)
	}
	w.Missing = func(task.Binding) error { return &domain.CodexFailure{Code: codex.DaemonUnavailable} }
	if s := e.status(id); s.Capabilities != (task.Capabilities{}) {
		t.Fatal("without a Codex", s.Capabilities)
	}
}
