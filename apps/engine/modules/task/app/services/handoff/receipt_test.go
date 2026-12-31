package handoff

import (
	"bytes"
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

// A turn that was recorded is settled by reading alone, in the same run too: the
// route its lost answer fenced still stores what is known.
func TestALostCreateIsSettledFromItsRecordedTurn(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		e.codex.lost = "recorded"
		out, err := forCaller(e.Service, allowed).Create(context.Background(), creating("op"))
		if err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		if restarted {
			e = e.restart()
		}
		e.codex.lost, e.codex.down = "", true
		if s := e.status(out.TaskID); s.Row.Pending != task.Create {
			t.Fatal("settled without an observation", s)
		}
		e.codex.down = false
		if s := e.status(out.TaskID); s.Row.Pending != "" || s.Row.Lifecycle != task.Running || s.Row.DispatchID != "op" || s.Capabilities != (task.Capabilities{Cancel: true}) {
			t.Fatal(s)
		}
		if again := e.created("op"); again != out.TaskID || e.codex.sent() != 1 {
			t.Fatal("sent again", e.codex.sent())
		}
		if stop, err := forCaller(e.Service, allowed).Stop(context.Background(), stopping(out.TaskID, "op", "stop")); err != nil || !stop.Receipt.CancelRequested {
			t.Fatal("a settled task cannot be stopped", stop, err)
		}
	}
}

// The thread is recorded before a turn is asked for in it, so no thread means
// that there is no worker, and the folder is free.
func TestACreateWithoutAThreadStartedNoWorker(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		e.codex.lost = "start"
		out, err := forCaller(e.Service, allowed).Create(context.Background(), creating("op"))
		if err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		if restarted {
			e = e.restart()
		}
		e.codex.lost = ""
		e.created("second")
		if s := e.status(out.TaskID); s.Row.Lifecycle != task.Refused || s.Row.Pending != "" {
			t.Fatal(s)
		}
		if again, err := forCaller(e.Service, allowed).Create(context.Background(), creating("op")); err != nil || again.Receipt != (task.Receipt{State: task.Rejected, Code: task.NotStarted}) || e.codex.sent() != 2 {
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
				dispatch, unsettled, id := "", task.Unknown, e.taskID("op")
				if action == task.Continue {
					dispatch, unsettled, id = "before", task.Completed, e.created("before")
					e.codex.end("before", task.Completed, "")
				}
				if e.codex.lost = name; !found {
					e.codex.lost = "thread"
				}
				send := func() (task.Receipt, error) {
					if action == task.Create {
						out, err := forCaller(e.Service, allowed).Create(context.Background(), creating("op"))
						if err != nil {
							return task.Receipt{}, err
						}
						return out.Receipt, nil
					}
					out, err := forCaller(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "before", "op")))
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
				if receipt, err := send(); err != nil || receipt.State != task.Uncertain {
					t.Fatal(action, name, receipt, err)
				}
				e.codex.lost = ""
				if name == "a turn of the owner" {
					e.codex.starts(task.Reference{ThreadID: "thread-" + id, TurnID: "another"}, "")
				}
				if restarted {
					e = e.restart()
				}
				sent := e.codex.sent()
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
				if _, err := forCaller(e.Service, allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.codex.sent() != sent {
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
			e.codex.end("before", task.Completed, "")
			e.status(id) // The reading client is connected.
			e.codex.lost = "turn"
			if action == task.Create {
				id = e.taskID("op")
				if out, err := forCaller(e.Service, allowed).Create(context.Background(), creating("op")); err != nil || out.Receipt.State != task.Uncertain {
					t.Fatal(out, err)
				}
			} else if out, err := forCaller(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "before", "op"))); err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal(out, err)
			}
			e.codex.lost = ""
			for _, client := range e.clients {
				client.severed.Store(true)
			}
			if restarted {
				e = e.restart()
				e.codex.down = true
				if s := e.status(id); s.Row.Pending != action || s.Observed {
					t.Fatal("settled without a reading", s)
				}
				e.codex.down = false
			}
			if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != task.Running || !s.Observed {
				t.Fatal(action, restarted, "the turn is not found", s)
			}
			if out, err := forCaller(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested {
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
		e.codex.lost = "turn"
		if out, err := forCaller(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Requested || out.Ended || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		if s := e.status(id); s.Row.Pending != task.Cancel || s.Row.Lifecycle != task.Running {
			t.Fatal("a running turn settled its stop", s)
		}
		e.codex.end("op", end, "")
		if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != end || s.Row.CancelRequested != (want == task.Known) {
			t.Fatal(end, s)
		}
		op, err := forCaller(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "stop"})
		if err != nil || op.Receipt.State != want || want == task.Uncertain && op.Receipt != neverKnown || op.Action != task.Cancel || e.codex.sent() != 2 {
			t.Fatal(end, op, err)
		}
		if out, err := forCaller(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Ended || out.Receipt != op.Receipt || e.codex.sent() != 2 {
			t.Fatal(end, "the end is not told", out, err)
		}
	}
}

func TestARecordedAcknowledgementSettlesAControl(t *testing.T) {
	for _, action := range []task.Action{task.Message, task.Cancel} {
		e := start(t)
		id := e.created("op")
		e.codex.lost = "recorded"
		if action == task.Message {
			if out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "control")); err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal(out, err)
			}
		} else if out, err := forCaller(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "control")); err != nil || !out.Receipt.CancelRequested {
			t.Fatal("the look after the stop was not told", out, err)
		}
		s := e.status(id)
		op, err := forCaller(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "control"})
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
		e.codex.lost = "turn"
		if out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		e.codex.lost = ""
		if ended {
			e.codex.end("op", task.Completed, "done")
		}
		if s := e.status(id); s.Row.Pending != "" || !s.Observed {
			t.Fatal(ended, s)
		}
		out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer"))
		if err != nil || out.Receipt.State != task.Known || e.codex.sent() != 2 {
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
		e.codex.lost = lost
		if out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		e.codex.lost, e.codex.unread = "", true
		e.codex.end("op", task.Completed, "done")
		stored := e.bytes()
		if s := e.status(id); s.Row.Pending != task.Message || s.Observed {
			t.Fatal(lost, "an unread history settled it", s)
		}
		if !bytes.Equal(stored, e.bytes()) {
			t.Fatal(lost, "an unread history changed the journal")
		}
		e.codex.unread = false
		if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != task.Completed {
			t.Fatal(lost, s)
		}
		op, err := forCaller(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "steer"})
		if err != nil || op.Receipt.State != want || e.codex.sent() != 2 {
			t.Fatal(lost, op, err)
		}
	}
	e := start(t)
	id := e.created("op")
	e.codex.lost = "turn"
	if _, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.codex.lost, e.codex.unread = "", true
	if out, err := forCaller(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested {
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
	if e.codex.lost, e.codex.unnamed = "start", unnamed; unnamed {
		e.codex.lost = "turn"
	}
	if out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	e.codex.lost = ""
	e.codex.end("op", task.Completed, "done")
	e.created("second")
	if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != task.Completed {
		t.Fatal(s)
	}
	if out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt != neverKnown || e.codex.sent() != 3 {
		t.Fatal("an unknown message was told as known, or sent again", out, err)
	}
}

// It is stored as a refusal, for the journal knows no other settled form without
// evidence. Whoever reads it, by whatever way, is told that it is unknown.
func TestNoReaderTakesANeverKnownEffectForARefusal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.lost = "start" // The turn's history never shows it.
	if _, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.codex.lost = ""
	e.codex.end("op", task.Completed, "")
	if s := e.status(id); s.Row.Pending != "" {
		t.Fatal(s)
	}
	if !bytes.Contains(e.bytes(), []byte(`"State":"refused","Code":"TASK_OUTCOME_NEVER_KNOWN"`)) {
		t.Fatal("the stored form changed")
	}
	for _, restarted := range []bool{false, true} {
		if restarted {
			e = e.restart()
		}
		told := map[string]task.Receipt{}
		stored, err := e.store.Lookup(context.Background(), "steer")
		if err != nil {
			t.Fatal(err)
		}
		told["journal"] = stored.Receipt
		now, err := e.store.Read(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		again, err := e.store.Admit(context.Background(), stored.Intent, now.Revision, now.Task)
		if err != nil || again.Claimed {
			t.Fatal(again, err)
		}
		told["journal, asked to store it again"] = again.Operation.Receipt
		rows, err := e.store.List(context.Background())
		if err != nil || len(rows) != 1 || rows[0].Pending != "" || rows[0].Snapshot.Pending != "" {
			t.Fatal("the list still waits for it", rows, err)
		}
		owner, err := taskrepo.New(e.store, id)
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
		tasks, err := tasksvc.New(route, chatless{grant.Authority}, nil, nil, intent.Fingerprint, providerclient.NewProgress)
		if err != nil {
			t.Fatal(err)
		}
		read, err := tasks.Operation(context.Background(), tasksvc.OperationQuery{OperationID: "steer"})
		if err != nil {
			t.Fatal(err)
		}
		told["Task service"] = read.Receipt
		repeat, err := tasks.MessageExact(context.Background(), tasksvc.MessageExactCommand{OperationID: "steer", TaskID: id, Message: "and this", ExpectedDispatchID: "op"})
		if err != nil {
			t.Fatal(err)
		}
		told["Task service, repeated"] = repeat.Receipt
		op, err := forCaller(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "steer"})
		if err != nil {
			t.Fatal(err)
		}
		told["operation"] = op.Receipt
		message, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer"))
		if err != nil {
			t.Fatal(err)
		}
		told["message, repeated"] = message.Receipt
		for reader, receipt := range told {
			if receipt != neverKnown {
				t.Error(restarted, reader, receipt)
			}
		}
		if e.codex.sent() != 2 {
			t.Fatal("sent again")
		}
	}
}

// chatless is the authority of a grant for a task without a Chat.
type chatless struct{ clientport.ProfileAuthority }

func (chatless) RecheckParent(context.Context, task.Parent) error { return nil }

var _ peer.Authority = chatless{}

// leaving is a journal whose caller goes as the rejection of a create begins.
type leaving struct {
	repo.ProfileJournal
	leave    context.CancelFunc
	rejected int
}

func (j *leaving) RejectUnstarted(ctx context.Context, before repo.Snapshot) error {
	j.rejected++
	j.leave()
	if err := ctx.Err(); err != nil {
		return err
	}
	return j.ProfileJournal.RejectUnstarted(ctx, before)
}

// A look that ends cuts no write of the journal short, and begins none after it.
func TestARejectionThatBeganIsWrittenWhole(t *testing.T) {
	e := start(t)
	e.codex.lost = "start"
	out, err := forCaller(e.Service, allowed).Create(t.Context(), creating("lost"))
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	stored, err := e.store.Read(t.Context(), out.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(t.Context())
	journal := &leaving{ProfileJournal: e.Service.d.Journal, leave: leave}
	e.Service.d.Journal = journal
	left, gone := context.WithCancel(t.Context())
	gone()
	if err := e.Service.rejectUnstarted(left, *stored); err != task.ErrUnavailable || journal.rejected != 0 {
		t.Fatal("a caller that left began a write", err, journal.rejected)
	}
	if err := e.Service.rejectUnstarted(ctx, *stored); err != nil || journal.rejected != 1 {
		t.Fatal(err, journal.rejected)
	}
	if op, err := e.store.Lookup(t.Context(), "lost"); err != nil || !op.Settled || op.Receipt.Code != task.NotStarted {
		t.Fatal(op, err)
	}
}
