package handoff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	projectdomain "github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestNewNeedsEveryPort(t *testing.T) {
	whole := start(t).d
	for name, missing := range map[string]func(*Dependencies){
		"origin":    func(d *Dependencies) { d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", "" },
		"journal":   func(d *Dependencies) { d.Journal = nil },
		"lifetime":  func(d *Dependencies) { d.Lifetime = nil },
		"grants":    func(d *Dependencies) { d.Grants = nil },
		"revisions": func(d *Dependencies) { d.Revisions = nil },
		"ids":       func(d *Dependencies) { d.IDs = nil },
		"clock":     func(d *Dependencies) { d.Clock = nil },
	} {
		d := whole
		missing(&d)
		if s, err := New(d); s != nil || err != task.ErrUnavailable {
			t.Fatal(name, s, err)
		}
	}
}

func TestATaskOfAChatIsNotShown(t *testing.T) {
	e := start(t)
	granted := e.grant
	binding, admission := granted.Selection.Binding(), task.AdmissionBinding{OwnerID: "owner"}
	if !e.visible(&granted, binding, task.Parent{}, admission) {
		t.Fatal("the grant hides its own task")
	}
	if e.visible(&granted, binding, task.Parent{ThreadID: "chat", TurnID: "turn"}, admission) {
		t.Fatal("a Chat task is shown")
	}
	if e.visible(&granted, binding, task.Parent{}, task.AdmissionBinding{}) {
		t.Fatal("a task of no owner is shown")
	}
}

func TestACallThatIsGoneStoresNothing(t *testing.T) {
	e := start(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stored := e.bytes()
	if out, err := For(e.Service, allowed).Create(ctx, creating("op")); err == nil || e.codex.sent() != 0 || !bytes.Equal(stored, e.bytes()) {
		t.Fatal(out, err)
	}
}

// How often the caller is asked is how many places may still keep a change back
// or withhold an answer.
func TestEachOperationAsksItsCallerAsOftenAsBefore(t *testing.T) {
	e := start(t)
	asked := 0
	call := For(e.Service, func(context.Context) error { asked++; return nil })
	ctx, id := context.Background(), e.taskID("op")
	for _, step := range []struct {
		name string
		want int
		ask  func() error
	}{
		{"create", 9, func() error { _, err := call.Create(ctx, creating("op")); return err }},
		{"status", 2, func() error { _, err := call.Status(ctx, StatusQuery{TaskID: id}); return err }},
		{"message", 8, func() error { _, err := call.Message(ctx, following(id, "op", "steer")); return err }},
		{"continue", 8, func() error {
			e.codex.end("op", task.Completed, "")
			_, err := call.Continue(ctx, ContinueCommand(following(id, "op", "next")))
			return err
		}},
		{"stop", 10, func() error { _, err := call.Stop(ctx, stopping(id, "next", "stop")); return err }},
	} {
		asked = 0
		if err := step.ask(); err != nil || asked != step.want {
			t.Fatal(step.name, asked, err)
		}
	}
}

func TestACallWithoutACallerReadsNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.reads = 0
	call, ctx, stored := For(e.Service, nil), context.Background(), e.bytes()
	failed := func(_ any, err error) error { return err }
	for name, err := range map[string]error{
		"catalogue": failed(call.Catalogue(ctx, CatalogueQuery{})),
		"list":      failed(call.List(ctx, ListQuery{})),
		"status":    failed(call.Status(ctx, StatusQuery{TaskID: id})),
		"result":    failed(call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"})),
		"operation": failed(call.Operation(ctx, OperationQuery{OperationID: "op"})),
		"create":    failed(call.Create(ctx, creating("next"))),
		"message":   failed(call.Message(ctx, following(id, "op", "steer"))),
		"continue":  failed(call.Continue(ctx, ContinueCommand(following(id, "op", "next")))),
		"stop":      failed(call.Stop(ctx, stopping(id, "op", "stop"))),
	} {
		if err != task.ErrUnavailable {
			t.Error(name, err)
		}
	}
	if e.reads != 0 || e.codex.sent() != 1 || !bytes.Equal(stored, e.bytes()) {
		t.Fatal("something was read, stored or sent", e.reads)
	}
}

func following(taskID, dispatchID, operation string) MessageCommand {
	return MessageCommand{OperationID: operation, TaskID: taskID, DispatchID: dispatchID, Message: "and this"}
}

// The caller fails one question before its message or stop is stored. Another call
// is another caller, and the turn keeps its steering.
func TestAControlRefusedBeforeItWasStoredCostsTheTurnNothing(t *testing.T) {
	// Two are asked by the service, the others where the intent is stored. There a
	// stop that was refused is tried once more, and its caller asked again.
	for action, least := range map[task.Action]int{task.Message: 3, task.Cancel: 2} {
		refusals := 0
		for at, stored := 0, false; !stored; at++ {
			e := start(t)
			id := e.created("op")
			asked := 0
			caller := func(context.Context) error {
				if asked++; asked == at+1 {
					return task.ErrState
				}
				return nil
			}
			var err error
			if action == task.Message {
				command := following(id, "op", "gone")
				_, err = For(e.Service, caller).Message(context.Background(), command)
			} else {
				command := stopping(id, "op", "gone")
				_, err = For(e.Service, caller).Stop(context.Background(), command)
			}
			op, lookup := e.store.Lookup(context.Background(), "gone")
			if lookup != nil {
				t.Fatal(lookup)
			}
			if stored = op != nil; stored {
				continue
			}
			if refusals++; !errors.Is(err, task.ErrState) || e.codex.sent() != 1 {
				t.Fatal(action, at, err)
			}
			if s := e.status(id); !s.Capabilities.Message || !s.Capabilities.Cancel {
				t.Fatal(action, at, "the turn lost its control", s)
			}
			if out, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
				t.Fatal(action, at, "the next message is refused", out, err)
			}
		}
		if refusals < least {
			t.Fatal(action, "never refused late", refusals)
		}
	}
}

// The caller goes once its message or stop is stored, for one question or for good.
// Either way the turn runs on: it takes another message after a message, and after
// a stop that was not sent another stop.
func TestAControlWhoseCallerGoesOnceItIsStoredCostsTheTurnNothing(t *testing.T) {
	for _, action := range []task.Action{task.Message, task.Cancel} {
		for _, lasting := range []bool{false, true} {
			seen := map[string]bool{}
			for at, refused := 0, true; refused; at++ {
				e := start(t)
				id := e.created("op")
				asked := 0
				refused = false
				caller := func(context.Context) error {
					if op, err := e.store.Lookup(context.Background(), "gone"); err != nil || op == nil {
						return err
					}
					if asked++; asked == at+1 || lasting && asked > at {
						refused = true
						return task.ErrUnavailable
					}
					return nil
				}
				ask := func(caller func(context.Context) error, operation string) (task.Receipt, error) {
					if action == task.Cancel {
						command := stopping(id, "op", operation)
						out, err := For(e.Service, caller).Stop(context.Background(), command)
						if err != nil {
							return task.Receipt{}, err
						}
						return out.Receipt, nil
					}
					command := following(id, "op", operation)
					out, err := For(e.Service, caller).Message(context.Background(), command)
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
				told, err := ask(caller, "gone")
				op, lookup := e.store.Lookup(context.Background(), "gone")
				if lookup != nil || op == nil || !op.Settled || op.Receipt.State == task.Uncertain {
					t.Fatal(action, lasting, at, op, lookup)
				}
				if err != nil && !errors.Is(err, task.ErrUnknown) || err == nil && told != op.Receipt || lasting && refused && err == nil {
					t.Fatal(action, lasting, at, "told", told, err)
				}
				known := op.Receipt.State == task.Known
				if known != (e.codex.sent() == 2) {
					t.Fatal(action, lasting, at, op.Receipt, e.codex.sent())
				}
				if seen[op.Receipt.Code] = true; known && action == task.Cancel {
					continue // An acknowledged stop is the last word.
				}
				if s := e.status(id); s.Row.Pending != "" || !s.Capabilities.Cancel || s.Capabilities.Message != (action == task.Message) {
					t.Fatal(action, lasting, at, op.Receipt, "the turn lost its control", s)
				}
				if again, err := ask(allowed, "next"); err != nil || again.State != task.Known {
					t.Fatal(action, lasting, at, op.Receipt, "the turn takes no other one", again, err)
				}
			}
			if !seen[task.NotSent] || !seen["TASK_AUTHORITY_REFUSED"] || !seen[""] {
				t.Fatal(action, lasting, "never kept back at each point", seen)
			}
		}
	}
}

// The caller goes for good while Codex starts the turn. It is told nothing, but the
// start is stored as known, so the next caller steers the turn.
func TestAStartWhoseCallerGoesOnceItWasSentStaysKnown(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		e, gone := start(t), false
		id := e.taskID("op")
		if action == task.Continue {
			id = e.created("before")
			e.codex.end("before", task.Completed, "")
		}
		e.codex.began = func() { gone = true }
		caller := func(context.Context) error {
			if gone {
				return task.ErrUnavailable
			}
			return nil
		}
		var err error
		if action == task.Create {
			command := creating("op")
			_, err = For(e.Service, caller).Create(context.Background(), command)
		} else {
			command := ContinueCommand(following(id, "before", "op"))
			_, err = For(e.Service, caller).Continue(context.Background(), command)
		}
		if !gone || !errors.Is(err, task.ErrUnknown) {
			t.Fatal(action, "told", err)
		}
		if op, err := e.store.Lookup(context.Background(), "op"); err != nil || op == nil || op.Receipt.State != task.Known || op.Receipt.Reference.TurnID == "" {
			t.Fatal(action, "stored", op, err)
		}
		if out, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
			t.Fatal(action, "the turn takes no message", out, err)
		}
	}
}

// A turn that was recorded is settled by reading alone, in the same run too: the
// route its lost answer fenced still stores what is known.
func TestALostCreateIsSettledFromItsRecordedTurn(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		e.codex.lost = "recorded"
		out, err := For(e.Service, allowed).Create(context.Background(), creating("op"))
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
		if stop, err := For(e.Service, allowed).Stop(context.Background(), stopping(out.TaskID, "op", "stop")); err != nil || !stop.Receipt.CancelRequested {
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
		out, err := For(e.Service, allowed).Create(context.Background(), creating("op"))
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
		if again, err := For(e.Service, allowed).Create(context.Background(), creating("op")); err != nil || again.Receipt != (task.Receipt{State: task.Rejected, Code: task.NotStarted}) || e.codex.sent() != 2 {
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
						out, err := For(e.Service, allowed).Create(context.Background(), creating("op"))
						if err != nil {
							return task.Receipt{}, err
						}
						return out.Receipt, nil
					}
					out, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "before", "op")))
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
				if _, err := For(e.Service, allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.codex.sent() != sent {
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
				if out, err := For(e.Service, allowed).Create(context.Background(), creating("op")); err != nil || out.Receipt.State != task.Uncertain {
					t.Fatal(out, err)
				}
			} else if out, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "before", "op"))); err != nil || out.Receipt.State != task.Uncertain {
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
			if out, err := For(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested {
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
		if out, err := For(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Requested || out.Ended || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		if s := e.status(id); s.Row.Pending != task.Cancel || s.Row.Lifecycle != task.Running {
			t.Fatal("a running turn settled its stop", s)
		}
		e.codex.end("op", end, "")
		if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != end || s.Row.CancelRequested != (want == task.Known) {
			t.Fatal(end, s)
		}
		op, err := For(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "stop"})
		if err != nil || op.Receipt.State != want || want == task.Uncertain && op.Receipt != neverKnown || op.Action != task.Cancel || e.codex.sent() != 2 {
			t.Fatal(end, op, err)
		}
		if out, err := For(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Ended || out.Receipt != op.Receipt || e.codex.sent() != 2 {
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
			if out, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "control")); err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal(out, err)
			}
		} else if out, err := For(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "control")); err != nil || !out.Receipt.CancelRequested {
			t.Fatal("the look after the stop was not told", out, err)
		}
		s := e.status(id)
		op, err := For(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "control"})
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
		if out, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
			t.Fatal(out, err)
		}
		e.codex.lost = ""
		if ended {
			e.codex.end("op", task.Completed, "done")
		}
		if s := e.status(id); s.Row.Pending != "" || !s.Observed {
			t.Fatal(ended, s)
		}
		out, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer"))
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
		if out, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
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
		op, err := For(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "steer"})
		if err != nil || op.Receipt.State != want || e.codex.sent() != 2 {
			t.Fatal(lost, op, err)
		}
	}
	e := start(t)
	id := e.created("op")
	e.codex.lost = "turn"
	if _, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.codex.lost, e.codex.unread = "", true
	if out, err := For(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != nil || !out.Receipt.CancelRequested {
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
	if out, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	e.codex.lost = ""
	e.codex.end("op", task.Completed, "done")
	e.created("second")
	if s := e.status(id); s.Row.Pending != "" || s.Row.Lifecycle != task.Completed {
		t.Fatal(s)
	}
	if out, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt != neverKnown || e.codex.sent() != 3 {
		t.Fatal("an unknown message was told as known, or sent again", out, err)
	}
}

// It is stored as a refusal, for the journal knows no other settled form without
// evidence. Whoever reads it, by whatever way, is told that it is unknown.
func TestNoReaderTakesANeverKnownEffectForARefusal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.lost = "start" // The turn's history never shows it.
	if _, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil {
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
		op, err := For(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "steer"})
		if err != nil {
			t.Fatal(err)
		}
		told["operation"] = op.Receipt
		message, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "steer"))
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

// held is a run whose next operation waits until the test lets it go.
func held(t *testing.T, s *serving, call func() error) (release func(), answered <-chan error) {
	t.Helper()
	inside, resume := make(chan struct{}), make(chan struct{})
	s.scripted.during = func(capability.HandoffCaller) { close(inside); <-resume }
	out := make(chan error, 1)
	go func() { out <- call() }()
	<-inside
	release = sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	return release, out
}

// retiring runs Retire aside and waits until it takes no more calls.
func retiring(t *testing.T, run *Run) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run.Retire(context.Background()) }()
	for deadline := time.Now().Add(5 * time.Second); !run.retiring(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never closed")
		}
	}
	return done
}

func pending(t *testing.T, what string, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatal(what, err)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRetireWaitsForAChangeUnderWayAndTakesNoMore(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	release, answered := held(t, s, s.create)
	retired := retiring(t, s.Run)
	if err := s.catalogue(); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	pending(t, "retired over a change under way", retired)
	if s.retired.Load() != 0 {
		t.Fatal("the lifetime ended under a change")
	}
	// A second caller waits for the first and is told the same.
	again := retiring(t, s.Run)
	pending(t, "a second end did not wait", again)
	release()
	if err := <-retired; err != nil || <-again != nil || s.retired.Load() != 1 || <-answered != nil {
		t.Fatal(err, s.retired.Load())
	}
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal("the lifetime was ended twice", err, s.retired.Load())
	}
}

// Settle is the first part of the end: it takes no more, waits for the change and
// ends no lifetime. What it could not wait for stays unknown in Retire.
func TestSettleWaitsForAChangeAndEndsNoLifetime(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	release, answered := held(t, s, s.create)
	settled := make(chan struct{})
	go func() { s.Settle(context.Background()); close(settled) }()
	select {
	case <-settled:
		t.Fatal("settled over a change under way")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	<-settled
	if <-answered != nil || s.retired.Load() != 0 {
		t.Fatal("the lifetime was ended", s.retired.Load())
	}
	if err := s.catalogue(); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal(err, s.retired.Load())
	}
	(*Run)(nil).Settle(context.Background())

	s = served(Rights{See: true, Control: true}, nil)
	s.patience = 20 * time.Millisecond
	release, _ = held(t, s, s.create)
	s.Settle(context.Background())
	release()
	if err := s.Retire(context.Background()); !errors.Is(err, task.ErrUnknown) || s.retired.Load() != 1 {
		t.Fatal("a change that outlasted the wait", err, s.retired.Load())
	}
}

// A change taken before the end of the run may still wait to be sent. It then
// sends nothing: no work starts under a Quit. A stop goes on, for it ends work.
func TestAChangeThatWaitsSendsNothingOnceTheRunEnds(t *testing.T) {
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			s := served(Rights{See: true, Control: true}, nil)
			inside, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			t.Cleanup(release)
			var before, after error
			s.scripted.during = func(caller capability.HandoffCaller) {
				before = caller(context.Background())
				close(inside)
				<-resume
				after = caller(context.Background())
			}
			answered := make(chan struct{})
			go func() {
				defer close(answered)
				_, _ = change(context.Background(), s.connector())
			}()
			<-inside
			retired := retiring(t, s.Run)
			release()
			<-answered
			if err := <-retired; err != nil {
				t.Fatal(err)
			}
			var want error
			if name != "stop" {
				want = task.ErrUnavailable
			}
			if before != nil || !errors.Is(after, want) {
				t.Fatal(before, after)
			}
		})
	}
}

// Either end may begin while the lease is asked for the last time before a change is
// sent. A stop outlives only the end of the run.
func TestAnEndDuringTheLastCheckSendsNothing(t *testing.T) {
	for name, change := range changes {
		for ending, begin := range map[string]func(*testing.T, *serving) <-chan error{
			"run":       func(t *testing.T, s *serving) <-chan error { return retiring(t, s.Run) },
			"connector": func(_ *testing.T, s *serving) <-chan error { s.slotted.stopped.Store(true); return nil },
		} {
			t.Run(name+" "+ending, func(t *testing.T) {
				s := served(Rights{See: true, Control: true}, nil)
				var retired <-chan error
				var last error
				s.scripted.during = func(caller capability.HandoffCaller) {
					s.slotted.asked = sync.OnceFunc(func() { retired = begin(t, s) })
					last = caller(context.Background())
				}
				_, _ = change(context.Background(), s.connector())
				if retired != nil {
					if err := <-retired; err != nil {
						t.Fatal(err)
					}
				}
				var want error
				if name != "stop" || ending == "connector" {
					want = task.ErrUnavailable
				}
				if last != want {
					t.Fatal(last)
				}
			})
		}
	}
}

// A read is not waited for: the end of the lifetime cuts it, and it is joined.
func TestRetireEndsTheLifetimeUnderAReadAndThenJoinsIt(t *testing.T) {
	s := served(Rights{See: true}, nil)
	ending := make(chan struct{})
	s.retire = func(ctx context.Context, join func(context.Context) bool) error {
		close(ending)
		if !join(ctx) {
			return task.ErrState
		}
		return nil
	}
	release, answered := held(t, s, s.catalogue)
	retired := retiring(t, s.Run)
	select {
	case <-ending:
	case <-time.After(5 * time.Second):
		t.Fatal("the end of the lifetime waited for a read")
	}
	pending(t, "retired without joining the read", retired)
	release()
	if err := <-retired; err != nil || <-answered != nil {
		t.Fatal(err)
	}
}

// A change that outlasts its wait leaves the end unknown, also when it returns
// after the lifetime ended, and every later Retire says the same.
func TestRetireThatOutlastsAChangeStaysUnknown(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	s.patience = 20 * time.Millisecond
	release, _ := held(t, s, s.create)
	s.retire = func(ctx context.Context, join func(context.Context) bool) error {
		release()
		if !join(ctx) {
			return task.ErrState
		}
		return nil
	}
	for range 2 {
		if err := s.Retire(context.Background()); !errors.Is(err, task.ErrUnknown) || errors.Is(err, task.ErrState) {
			t.Fatal(err)
		}
	}
}

// What is not under way needs no wait: neither an ended context nor a spent
// budget makes the end of an idle handoff unknown. On one processor nothing that
// the end starts aside runs before it looks.
func TestAnEndWithNothingUnderWayIsKnownWhateverTheContextSays(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, called := range []bool{false, true} {
		for range 50 {
			s := served(Rights{See: true, Control: true}, nil)
			if called {
				if err := s.create(); err != nil {
					t.Fatal(err)
				}
			}
			s.total = 0
			joined := false
			s.retire = func(ctx context.Context, join func(context.Context) bool) error {
				joined = ctx.Err() != nil && join(ctx)
				return nil
			}
			s.Settle(ended)
			if err := s.Retire(ended); err != nil || !joined {
				t.Fatal("after a call:", called, "told:", err, "joined:", joined)
			}
		}
	}
}

// A change under way is unknown under an ended context at once, and stays so
// though it returned before the lifetime ended.
func TestAChangeUnderWayIsUnknownToAnEndedContext(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	release, answered := held(t, s, s.create)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	s.Settle(ended)
	release()
	<-answered
	for range 2 {
		if err := s.Retire(ended); !errors.Is(err, task.ErrUnknown) || s.retired.Load() != 1 {
			t.Fatal(err, s.retired.Load())
		}
	}
}

// A read is no change: whether it was joined is the answer of the end of the
// lifetime alone, which runs in its own time under an ended context too. What the
// shared lifetime then says is TestTheScratchOfACallThatWasNotJoinedIsNotCalledJoined.
func TestRetireThatCannotJoinAReadTellsWhatItsEndSaidAndStillEndsTheLifetime(t *testing.T) {
	s := served(Rights{See: true}, nil)
	s.total = 20 * time.Millisecond
	held(t, s, s.catalogue)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	s.retire = func(ctx context.Context, join func(context.Context) bool) error {
		ran = ctx.Err() == nil && !join(ctx)
		return task.ErrState
	}
	err := s.Retire(ended)
	if !errors.Is(err, task.ErrState) || errors.Is(err, task.ErrUnknown) || !ran {
		t.Fatal(err, ran)
	}
}

// working is a scratch that shows how it was released.
type working struct{ closed []store.SelectedJoins }

func (w *working) Open(context.Context) (store.SelectedScratch, error) {
	return store.SelectedScratch{}, nil
}
func (w *working) Close(_ context.Context, joins store.SelectedJoins) error {
	w.closed = append(w.closed, joins)
	return nil
}

// shutting is a lifetime that shows its one end.
type shutting struct{ shut chan struct{} }

func (s *shutting) Close(context.Context) error { close(s.shut); return nil }

// A call that Retire could not join may still use the scratch, which is then not
// released as joined.
func TestTheScratchOfACallThatWasNotJoinedIsNotCalledJoined(t *testing.T) {
	directory, lifetime := &working{}, &shutting{shut: make(chan struct{})}
	shared := profile.NewShared(directory, func() (*shutting, error) { return lifetime, nil }, context.WithTimeout)
	s := served(Rights{See: true}, nil)
	s.tasks = func() (tasks, error) { _, err := shared.Open(); return s.scripted.For, err }
	s.retire, s.total = shared.Retire, 50*time.Millisecond
	held(t, s, s.catalogue)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Retire(ended); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("a call that was not joined was not told", err)
	}
	select {
	case <-lifetime.shut:
	case <-time.After(5 * time.Second):
		t.Fatal("the lifetime did not end under it")
	}
	_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
	if directory.closed[0].ReadHandlersDrained {
		t.Fatal("the scratch of a call still under way was called joined", directory.closed)
	}
}

func deadlines() *budget.Capability { return budget.New(time.Now, context.WithDeadline) }

// occupied is a lifetime another call never leaves.
type occupied struct {
	capability.HandoffLifetime
	entered chan struct{}
}

func (o occupied) Hold(ctx context.Context) (func(), error) {
	close(o.entered)
	<-ctx.Done()
	return nil, task.ErrUnavailable
}

func TestAWaitForATurnEndsWithTheExecutionAndLeavesItsCall(t *testing.T) {
	over, waited, inside := make(chan struct{}), make(chan error, 1), make(chan struct{})
	ctx := budget.Ending(t.Context(), over)
	go func() {
		_, err := patient{occupied{entered: inside}, deadlines()}.Hold(ctx)
		waited <- err
	}()
	<-inside
	select {
	case err := <-waited:
		t.Fatal("the wait ended by itself", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(over)
	select {
	case err := <-waited:
		if err != task.ErrUnavailable || ctx.Err() != nil {
			t.Fatal(err, ctx.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait outlived the Stop")
	}
}

// ownerWay is the engine's way for its owner: the granted selection under both
// rights, whatever the connector is granted.
type ownerWay struct {
	e     *engine
	gone  bool
	asked int
	// stopping is the way that only stops, nil for none.
	stopping *capability.HandoffGrant
	reduced  int
}

func (w *ownerWay) Stopping(_ context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	if w.stopping == nil || binding != w.stopping.Selection.Binding() {
		return nil, task.ErrUnavailable
	}
	w.reduced++
	grant := *w.stopping
	return &grant, nil
}

// proofless is the authority of a way that asks nothing of the folder.
type proofless struct{ binding task.Binding }

func (p proofless) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return task.Binding{}, task.ErrUnsupported
}
func (p proofless) Recheck(_ context.Context, binding task.Binding) error {
	if binding != p.binding {
		return task.ErrIdentity
	}
	return nil
}

// stopsOnly gives the owner the way that only stops, beside the live one.
func (w *ownerWay) stopsOnly() *ownerWay {
	grant := w.e.grant
	binding := grant.Selection.Binding()
	grant.See, grant.Control, grant.Capabilities = true, true, task.Capabilities{Cancel: true}
	grant.Selection, grant.Authority = selection{binding: binding, approval: "stop only"}, proofless{binding}
	w.stopping = &grant
	return w
}

func (w *ownerWay) Owner(_ context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	w.asked++
	grant := w.e.grant
	if w.gone || binding != grant.Selection.Binding() {
		return nil, task.ErrUnavailable
	}
	grant.See, grant.Control, grant.Authority = true, true, approval{w.e, grant.Selection}
	return &grant, nil
}

// switchedOff takes everything from the connector: no right and no route.
func (e *engine) switchedOff() *engine {
	e.grant.See, e.grant.Control, e.published = false, false, task.ErrUnavailable
	return e
}

func (e *engine) owner(ways capability.HandoffOwners) *Owner {
	e.t.Helper()
	o, err := newOwner(e.d, ways)
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

func pressing(taskID, operation string) OwnerStop {
	return OwnerStop{OperationID: operation, TaskID: taskID, DispatchID: "op"}
}

func TestTheOwnerStopsATurnWithTheConnectorSwitchedOff(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		if restarted {
			e = e.restart()
		}
		o := e.switchedOff().owner(&ownerWay{e: e})
		if _, err := For(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "theirs")); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal("the connector was not switched off", err)
		}
		for range 2 {
			out, err := o.Stop(context.Background(), pressing(id, "stop"))
			if err != nil || !out.Requested || out.Ended || !out.Receipt.CancelRequested || e.codex.sent() != 2 {
				t.Fatal(restarted, out, err)
			}
		}
		if _, err := o.Stop(context.Background(), OwnerStop{OperationID: "other", TaskID: id, DispatchID: "stale"}); !errors.Is(err, ErrDispatch) || e.codex.sent() != 2 {
			t.Fatal("stale dispatch", err)
		}
		e.codex.end("op", task.Interrupted, "")
		if out, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil || !out.Ended || e.codex.sent() != 2 {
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
		way := &ownerWay{e: e}
		o := e.owner(way)
		e.recheck = refusal
		if out, err := o.Stop(context.Background(), pressing(id, "none")); out != nil || err == nil || e.codex.sent() != 1 {
			t.Fatal(refusal, "stopped without a way", out, err)
		}
		way.stopsOnly()
		for range 2 {
			out, err := o.Stop(context.Background(), pressing(id, "stop"))
			if err != nil || !out.Requested || !out.Receipt.CancelRequested || e.codex.sent() != 2 || way.reduced == 0 {
				t.Fatal(refusal, out, err, e.codex.sent())
			}
		}
		if out, err := o.Stop(context.Background(), OwnerStop{OperationID: "other", TaskID: id, DispatchID: "stale"}); out != nil || !errors.Is(err, ErrDispatch) || e.codex.sent() != 2 {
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
	e.recheck = task.ErrIdentity
	d := e.d
	lifetime := &contested{HandoffLifetime: e.d.Lifetime}
	d.Lifetime = lifetime
	o, err := newOwner(d, (&ownerWay{e: e}).stopsOnly())
	if err != nil {
		t.Fatal(err)
	}
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if out != nil || !errors.Is(err, capability.ErrHandoffHeld) || lifetime.claims != 2 || e.codex.sent() != 1 {
		t.Fatal(out, err, lifetime.claims)
	}
}

// A live route that passes is the way, and the other one is not asked for.
func TestTheOwnersStopTakesTheLiveRouteWhileItPasses(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := (&ownerWay{e: e}).stopsOnly()
	if out, err := e.owner(way).Stop(context.Background(), pressing(id, "stop")); err != nil || !out.Receipt.CancelRequested || way.reduced != 0 {
		t.Fatal(out, err, way.reduced)
	}
}

// Whoever held the grant of the way that only stops could start, steer or go on
// with nothing over it.
func TestTheWayThatOnlyStopsStartsAndSteersNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.grant = *(&ownerWay{e: e}).stopsOnly().stopping
	if out, err := For(e.Service, allowed).Message(context.Background(), following(id, "op", "message")); out != nil || err == nil {
		t.Fatal("message", out, err)
	}
	e.codex.end("op", task.Completed, "")
	if out, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "continue"))); out != nil || err == nil {
		t.Fatal("continue", out, err)
	}
	if out, err := For(e.Service, allowed).Create(context.Background(), creating("create")); out != nil || err == nil {
		t.Fatal("create", out, err)
	}
	if e.codex.sent() != 1 {
		t.Fatal("sent", e.codex.sent())
	}
}

func TestAnOwnersStopWithoutAWayStoresNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.switchedOff().owner(&ownerWay{e: e, gone: true})
	stored := e.bytes()
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if out != nil || !errors.Is(err, task.ErrUnavailable) || errors.Is(err, task.ErrUnknown) || e.codex.sent() != 1 || !bytes.Equal(stored, e.bytes()) {
		t.Fatal(out, err)
	}
}

// A stop that is stored may have been sent: without a way it is not told as
// refused, and it is never sent again.
func TestAnOwnersStoredStopIsNeverToldAsRefusedNorSentAgain(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := &ownerWay{e: e}
	o := e.owner(way)
	e.codex.lost = "turn"
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if err != nil || out.Receipt.State != task.Uncertain || out.Ended || e.codex.sent() != 2 {
		t.Fatal(out, err)
	}
	e.codex.lost = ""
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil || out.Receipt.State != task.Uncertain || e.codex.sent() != 2 {
		t.Fatal("asked twice", out, err)
	}
	way.gone = true
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, task.ErrUnknown) || e.codex.sent() != 2 {
		t.Fatal(out, err)
	}
}

func TestAnOwnersStopKeepsTheProofsOfTheService(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.owner(&ownerWay{e: e})
	for name, c := range map[string]struct {
		command OwnerStop
		want    error
	}{
		"no operation":    {OwnerStop{TaskID: id, DispatchID: "op"}, task.ErrInvalid},
		"no such task":    {pressing("t-000000000000000000000000", "stop"), task.ErrNotFound},
		"another's press": {pressing(id, "op"), task.ErrConflict},
	} {
		if out, err := o.Stop(context.Background(), c.command); out != nil || !errors.Is(err, c.want) || e.codex.sent() != 1 {
			t.Fatal(name, out, err)
		}
	}
	e.grant.Capabilities.Cancel = false
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, task.ErrUnsupported) || e.codex.sent() != 1 {
		t.Fatal("a stop without the proof of an interrupt", out, err)
	}
}

func TestTheOwnerSeesTheirTasksWhateverIsGranted(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := &ownerWay{e: e}
	o := e.switchedOff().owner(way)
	rows, err := o.List(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if r := rows[0]; r.TaskID != id || r.DispatchID != "op" || r.Lifecycle != task.Running || r.Folder != "/fixture/project" || r.StartedAt != 1 || r.SeenAt != 1 || !r.CanStop {
		t.Fatal(r)
	}
	// No way, no stop, but the row stays.
	way.gone = true
	if rows, err := o.List(context.Background()); err != nil || len(rows) != 1 || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	// Nor without the proof of an interrupt, or once a stop was asked.
	way.gone, e.grant.Capabilities.Cancel = false, false
	if rows, err := o.List(context.Background()); err != nil || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	e.grant.Capabilities.Cancel = true
	if _, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil {
		t.Fatal(err)
	}
	if rows, err := o.List(context.Background()); err != nil || !rows[0].CancelRequested || rows[0].CanStop {
		t.Fatal(rows, err)
	}
}

// A turn that ended by itself while nobody looked still reads as running: the
// report of Codex is told beside that, and no stop is offered.
func TestATurnCodexReportedAsEndedIsNotOfferedAStop(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if err := e.codex.report("op", task.ExecutionEvent{EventID: "end", Kind: task.ProviderTerminal, ReportedLifecycle: task.Completed}); err != nil {
		t.Fatal(err)
	}
	way := &ownerWay{e: e}
	o := e.switchedOff().owner(way)
	rows, err := o.List(context.Background())
	if err != nil || len(rows) != 1 || rows[0].TaskID != id || rows[0].Lifecycle != task.Running || rows[0].Reported != task.Completed || rows[0].CanStop || way.asked != 0 {
		t.Fatal(rows, err, way.asked)
	}
}

type listed struct {
	repo.ProfileJournal
	rows []repo.ProfileTask
}

func (l listed) List(context.Context) ([]repo.ProfileTask, error) { return l.rows, nil }

func TestTheOwnersListPutsWorkFirstThenTheLastHeardOf(t *testing.T) {
	e := start(t)
	stored := func(n int, lifecycle task.Lifecycle, seen uint64) repo.ProfileTask {
		var found repo.ProfileTask
		found.Seen = seen
		found.Snapshot.Task = task.Task{ID: fmt.Sprintf("t-%024d", n), Binding: e.grant.Selection.Binding(), Run: task.Run{Lifecycle: lifecycle}}
		found.Snapshot.Task.Admission.Binding.OwnerID = "owner"
		return found
	}
	rows := []repo.ProfileTask{stored(1, task.Completed, 0), stored(2, task.Completed, 10), stored(3, task.Running, 5),
		stored(4, task.Failed, 20), stored(5, task.Unknown, 0), stored(6, task.Completed, 0)}
	other, chat := stored(7, task.Running, 99), stored(8, task.Running, 99)
	other.Snapshot.Task.Admission.Binding.OwnerID = "another"
	chat.Snapshot.Task.Parent = task.Parent{ThreadID: "thread", TurnID: "turn"}
	ended := stored(9, task.Running, 15)
	ended.Reported = task.Completed
	// A report ends only the running turn it was made of: not a turn about to
	// start, though a message to the ended one may still be pending.
	reported := func(n int, lifecycle task.Lifecycle, seen uint64, pending task.Action) repo.ProfileTask {
		found := stored(n, lifecycle, seen)
		found.Reported, found.Pending, found.Snapshot.Pending = task.Completed, pending, "next"
		return found
	}
	rows = append(rows, other, chat, ended, reported(10, task.Completed, 1, task.Continue),
		reported(11, task.Running, 2, task.Resume), reported(12, task.Running, 16, task.Message))
	for n := range maxRows {
		rows = append(rows, stored(100+n, task.Completed, 1))
	}
	d := e.d
	d.Journal = listed{rows: rows}
	o, err := newOwner(d, &ownerWay{e: e})
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.List(context.Background())
	if err != nil || len(got) != maxRows {
		t.Fatal(len(got), err)
	}
	for place, n := range []int{3, 11, 10, 5, 4, 12, 9, 2, 100} {
		if want := fmt.Sprintf("t-%024d", n); got[place].TaskID != want {
			t.Fatal(place, got[place].TaskID, want)
		}
	}
	for place, want := range []task.Lifecycle{"", "", "", "", "", task.Completed, task.Completed} {
		if got[place].Reported != want {
			t.Fatal(place, got[place].TaskID, got[place].Reported)
		}
	}
}

func TestSightGivesOnlyReadsAndControlAddsTheChanges(t *testing.T) {
	seen, controlled := served(Rights{See: true}, nil), served(Rights{See: true, Control: true}, nil)
	if c := seen.connector(); !c.Sees() || c.Controls() {
		t.Fatal("sight", c.Sees(), c.Controls())
	}
	if c := controlled.connector(); !c.Sees() || !c.Controls() {
		t.Fatal("control", c.Sees(), c.Controls())
	}
	if seen.opens != 0 || controlled.opens != 0 || len(seen.slotted.kinds) != 0 {
		t.Fatal("composing a slot opened the lifetime or took a lease")
	}
	for name, without := range map[string]func(*capability.HandoffSlot){
		"project": func(s *capability.HandoffSlot) { s.Project = nil },
		"read":    func(s *capability.HandoffSlot) { s.Read = nil }, "write": func(s *capability.HandoffSlot) { s.Write = nil },
		"publication": func(s *capability.HandoffSlot) { s.Published = nil }, "stop": func(s *capability.HandoffSlot) { s.Stopped = nil },
	} {
		slot := controlled.slotted.slot()
		without(&slot)
		if controlled.Over(slot).Sees() {
			t.Fatal("served without", name)
		}
	}
}

func TestEveryReadReachesItsOperation(t *testing.T) {
	s := served(Rights{See: true}, nil)
	c, ctx := s.connector(), context.Background()
	if out, err := c.Catalogue(ctx, CatalogueQuery{}); out == nil || err != nil {
		t.Fatal(out, err)
	}
	if out, err := c.List(ctx, ListQuery{Limit: 5, Cursor: "after"}); out == nil || err != nil || s.scripted.message != "list 5 after" {
		t.Fatal(out, err, s.scripted.message)
	}
	for _, asked := range []bool{true, false} {
		if out, err := c.Status(ctx, StatusQuery{TaskID: named, IncludeEvidence: asked}); out == nil || err != nil || s.scripted.message != "status "+named || s.scripted.evidence != asked {
			t.Fatal(out, err, s.scripted.message, s.scripted.evidence)
		}
	}
	if out, err := c.Result(ctx, ResultQuery{TaskID: named, DispatchID: "dispatch"}); out == nil || err != nil || s.scripted.message != "result "+named+" dispatch" {
		t.Fatal(out, err, s.scripted.message)
	}
	if out, err := c.Operation(ctx, OperationQuery{OperationID: "operation"}); out == nil || err != nil || s.scripted.message != "operation operation" {
		t.Fatal(out, err, s.scripted.message)
	}
	if s.opens != 1 || s.scripted.called != 6 {
		t.Fatal("the lifetime opened", s.opens, s.scripted.called)
	}
}

func TestEveryChangeReachesItsOperation(t *testing.T) {
	for name, told := range map[string]string{
		"create":   "create operation project " + head + " do the work",
		"message":  "message operation " + named + " dispatch go on",
		"continue": "continue operation " + named + " dispatch go on",
		"stop":     "stop operation " + named + " dispatch",
	} {
		s := served(Rights{See: true, Control: true}, nil)
		if _, err := changes[name](context.Background(), s.connector()); err != nil || s.scripted.message != told {
			t.Fatal(name, err, s.scripted.message)
		}
	}
}

func TestAChangeOutOfTimeReachesNothing(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	for name, millis := range map[string]string{"passed": "1", "too far": "99999999999999", "nothing": ""} {
		if out, err := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: millis}); out != nil || !errors.Is(err, task.ErrInvalid) {
			t.Fatal(name, out, err)
		}
	}
	// One whose call had ended is not a request that does not read.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := changes["create"](ended, s.connector()); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if s.opens != 0 || s.scripted.called != 0 || len(s.slotted.kinds) != 0 || s.grants.asked != 0 {
		t.Fatal("something ran", s.opens, s.scripted.called, s.slotted.kinds)
	}
}

func TestACallNeedsItsLeaseAndItsPublication(t *testing.T) {
	for name, withdraw := range map[string]func(*slotted){
		"lease refused": func(c *slotted) { c.refused.Store(true) },
		"lease ended":   func(c *slotted) { c.expired.Store(true) },
		"withdrawn":     func(c *slotted) { c.withdrawn.Store(true) },
		"stopped":       func(c *slotted) { c.stopped.Store(true) },
	} {
		s := served(Rights{See: true, Control: true}, nil)
		withdraw(s.slotted)
		if read, change := s.catalogue(), s.create(); read != task.ErrUnavailable || change != task.ErrUnavailable {
			t.Fatal(name, read, change)
		}
		if s.opens != 0 || s.scripted.called != 0 {
			t.Fatal(name, "reached the lifetime", s.opens, s.scripted.called)
		}
	}
}

// Reading the grant may make the scratch folder, so a change asks first whether
// its publication still names a task.
func TestAChangeAsksThePublicationBeforeItReadsTheGrant(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	s.slotted.withdrawn.Store(true)
	if err := s.create(); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if s.grants.asked != 0 || len(s.slotted.kinds) != 0 || s.opens != 0 {
		t.Fatal("a withdrawn publication was followed by", s.grants.asked, s.slotted.kinds, s.opens)
	}
}

func TestWithdrawalDuringACallWithholdsTheAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		err, want error
		effect    bool
	}{
		"a read":              {nil, task.ErrUnavailable, false},
		"a refused read":      {task.ErrNotFound, task.ErrUnavailable, false},
		"a read gone unknown": {task.ErrUnknown, task.ErrUnknown, false},
		"a stored create":     {nil, task.ErrUnknown, true},
		"an unknown create":   {task.ErrUnknown, task.ErrUnknown, true},
		// A repeat of a stored create can be answered with a refusal.
		"a refused create":       {task.ErrIdentity, task.ErrUnknown, true},
		"a create held by other": {capability.ErrHandoffHeld, capability.ErrHandoffHeld, true},
	} {
		for how, withdraw := range map[string]func(*slotted){
			"lease": func(s *slotted) { s.expired.Store(true) }, "publication": func(s *slotted) { s.withdrawn.Store(true) },
		} {
			s := served(Rights{See: true, Control: true}, nil)
			s.scripted.err = c.err
			s.scripted.during = func(caller capability.HandoffCaller) {
				if err := caller(context.Background()); err != nil {
					t.Fatal(name, how, "refused before the change", err)
				}
				withdraw(s.slotted)
				if err := caller(context.Background()); err != task.ErrUnavailable {
					t.Fatal(name, how, "the service was not told", err)
				}
			}
			var out any
			var err error
			if c.effect {
				made, failed := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: deadline()})
				out, err = made == nil, failed
			} else {
				found, failed := s.connector().Catalogue(context.Background(), CatalogueQuery{})
				out, err = found == nil, failed
			}
			if err != c.want || out != true {
				t.Fatal(name, how, err)
			}
		}
	}
}

func TestAChangeTakesAWriteLeaseUnlessTheRouteOnlyReads(t *testing.T) {
	for name, c := range map[string]struct {
		grants granting
		kind   string
	}{
		"writes":    {granting{sandbox: "workspace-write"}, "write"},
		"reads":     {granting{sandbox: "read-only"}, "read"},
		"not known": {granting{err: errors.New("unread")}, "write"},
	} {
		s := served(Rights{See: true, Control: true}, nil)
		*s.grants = c.grants
		if change, read := s.create(), s.catalogue(); change != nil || read != nil || !slices.Equal(s.slotted.kinds, []string{c.kind, "read"}) {
			t.Fatal(name, change, read, s.slotted.kinds)
		}
	}
}

// asking is a lifetime whose create, message and status wait for a Codex that does
// not answer.
type asking struct {
	*scripted
	began chan struct{}
}

func (a asking) For(caller capability.HandoffCaller, _ capability.ProjectAccess) calls {
	return waitingCall{a.scripted.For(caller, nil), a.began}
}

type waitingCall struct {
	calls
	began chan struct{}
}

func (a waitingCall) Create(ctx context.Context, c CreateCommand) (*CreateResult, error) {
	execution, cancel := deadlines().Execution(ctx)
	defer cancel()
	close(a.began)
	<-execution.Done()
	if ctx.Err() != nil {
		return nil, task.ErrUnavailable // Nothing could be settled any more.
	}
	return &CreateResult{TaskID: named, Accepted: true, Receipt: task.Receipt{State: task.Uncertain}}, nil
}

// Message is one whose intent was not stored yet.
func (a waitingCall) Message(ctx context.Context, _ MessageCommand) (*MessageResult, error) {
	execution, cancel := deadlines().Execution(ctx)
	defer cancel()
	close(a.began)
	<-execution.Done()
	return nil, task.ErrUnavailable
}

func (a waitingCall) Status(ctx context.Context, _ StatusQuery) (*StatusResult, error) {
	close(a.began)
	<-ctx.Done()
	return nil, task.ErrUnavailable
}

// An owner's Stop ends the wait for Codex. What is stored is still told, and a
// read is over.
func TestAStopEndsTheWaitForCodex(t *testing.T) {
	for name, c := range map[string]struct {
		call func(context.Context, *Connector) (any, error)
		want error
	}{
		"create":  {changes["create"], nil},
		"message": {changes["message"], task.ErrUnavailable},
		"status": {func(ctx context.Context, c *Connector) (any, error) {
			return c.Status(ctx, StatusQuery{TaskID: named})
		}, task.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			s := served(Rights{See: true, Control: true}, nil)
			waiting := asking{s.scripted, make(chan struct{})}
			s.tasks = func() (tasks, error) { return waiting.For, nil }
			over, answered := make(chan struct{}), make(chan error, 1)
			go func() {
				out, err := c.call(budget.Ending(context.Background(), over), s.connector())
				if made, ok := out.(*CreateResult); err == nil && (!ok || made.Receipt.State != task.Uncertain) {
					err = errors.New("another answer")
				}
				answered <- err
			}()
			<-waiting.began
			s.slotted.stopped.Store(true)
			close(over)
			select {
			case err := <-answered:
				if err != c.want {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the call outlived the Stop")
			}
		})
	}
}

// ownerScript answers the owner's operations with what the test put there.
type ownerScript struct {
	rows    []OwnedRow
	stopped StopResult
	err     error
	stops   []OwnerStop
	// bounded says whether a stop came with a deadline.
	bounded bool
}

func (o *ownerScript) List(context.Context) ([]OwnedRow, error) { return o.rows, o.err }

func (o *ownerScript) Stop(ctx context.Context, c OwnerStop) (*StopResult, error) {
	o.stops = append(o.stops, c)
	_, o.bounded = ctx.Deadline()
	if o.err != nil {
		return nil, o.err
	}
	return &o.stopped, nil
}

func press() OwnerStop {
	return OwnerStop{OperationID: "press", TaskID: named, DispatchID: "dispatch", DeadlineMillis: deadline()}
}

// The owner has their operations whatever the connector is granted.
func TestTheOwnerNeedsNoRight(t *testing.T) {
	for name, rights := range map[string]Rights{"off": {}, "see": {See: true}, "control": {See: true, Control: true}} {
		s := served(rights, &ownerWay{})
		if s.Owner() == nil || s.connector().Sees() != rights.See || s.connector().Controls() != rights.Control {
			t.Fatal(name)
		}
	}
	// Without the owner nothing changes: no right, no run.
	if served(Rights{}, nil).Run != nil || served(Rights{See: true}, nil).Owner() != nil {
		t.Fatal("the owner's operations without an owner")
	}
}

func TestAnOwnersCallIsBoundedAndTellsWhatItsOperationDid(t *testing.T) {
	s := served(Rights{}, &ownerWay{})
	s.owner.rows = []OwnedRow{{Folder: "/fixture/project"}}
	if rows, err := s.Owner().List(context.Background()); err != nil || len(rows) != 1 || rows[0].Folder != "/fixture/project" {
		t.Fatal(rows, err)
	}
	s.owner.stopped = StopResult{TaskID: named, Requested: true, Receipt: task.Receipt{State: task.Uncertain}}
	asked := press()
	out, err := s.Owner().Stop(context.Background(), asked)
	if err != nil || *out != s.owner.stopped || !s.owner.bounded || len(s.owner.stops) != 1 || s.owner.stops[0] != asked {
		t.Fatal(out, err, s.owner.stops)
	}
	// No slot, lease or grant was asked.
	if len(s.slotted.kinds) != 0 || s.grants.asked != 0 {
		t.Fatal("a lease or a grant was asked", s.slotted.kinds, s.grants.asked)
	}
	for _, want := range []error{task.ErrUnavailable, task.ErrNotFound, errors.Join(task.ErrUnknown, task.ErrNotFound)} {
		s.owner.err = want
		if out, err := s.Owner().Stop(context.Background(), press()); out != nil || err != want {
			t.Fatal(out, err)
		}
		if rows, err := s.Owner().List(context.Background()); rows != nil || err != want {
			t.Fatal(rows, err)
		}
	}
}

func TestAnOwnersStopOutOfTimeOpensNothing(t *testing.T) {
	s := served(Rights{}, &ownerWay{})
	late := press()
	late.DeadlineMillis = "1"
	if out, err := s.Owner().Stop(context.Background(), late); out != nil || !errors.Is(err, task.ErrInvalid) || s.opens != 0 {
		t.Fatal(out, err, s.opens)
	}
	// Nothing was called, so the end of the run has no lifetime to end.
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 0 {
		t.Fatal(err, s.retired.Load())
	}
	if rows, err := s.Owner().List(context.Background()); rows != nil || err != task.ErrUnavailable || s.opens != 0 {
		t.Fatal("answered after the end", rows, err)
	}
}

func TestTheEndOfTheRunEndsWhatTheOwnerOpened(t *testing.T) {
	s := served(Rights{}, &ownerWay{})
	if _, err := s.Owner().List(context.Background()); err != nil || s.opens != 1 {
		t.Fatal(err, s.opens)
	}
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal(err, s.retired.Load())
	}
}

// An opening that was not plainly refused may hide what this call repeats.
func TestAnOwnersCallOverAnUnprovedOpeningIsUnknown(t *testing.T) {
	s := served(Rights{}, &ownerWay{})
	s.opening = errors.New("journal said nothing")
	if out, err := s.Owner().Stop(context.Background(), press()); out != nil || err != task.ErrUnknown || len(s.owner.stops) != 0 {
		t.Fatal(out, err)
	}
}

const named = "t-0123456789abcdef01234567"

func deadline() string {
	return strconv.FormatInt(time.Now().Add(15*time.Second).UnixMilli(), 10)
}

type wall struct{}

func (wall) Now() time.Time { return time.Now() }

// scripted answers each operation with what the test put there, after during.
type scripted struct {
	during  func(capability.HandoffCaller)
	err     error
	called  int
	message string
	// evidence says whether the last status asked for it.
	evidence bool
}

func (s *scripted) ask(caller capability.HandoffCaller) error {
	s.called++
	if s.during != nil {
		s.during(caller)
	}
	return s.err
}

// scriptedCall is the scripted lifetime for one caller.
type scriptedCall struct {
	*scripted
	caller capability.HandoffCaller
}

func (s *scripted) For(caller capability.HandoffCaller, _ capability.ProjectAccess) calls {
	return scriptedCall{s, caller}
}

func (s scriptedCall) Catalogue(context.Context, CatalogueQuery) (*CatalogueResult, error) {
	return &CatalogueResult{}, s.ask(s.caller)
}
func (s scriptedCall) List(_ context.Context, q ListQuery) (*ListResult, error) {
	s.message = "list " + strconv.Itoa(q.Limit) + " " + q.Cursor
	return &ListResult{}, s.ask(s.caller)
}
func (s scriptedCall) Status(_ context.Context, q StatusQuery) (*StatusResult, error) {
	s.evidence, s.message = q.IncludeEvidence, "status "+q.TaskID
	return &StatusResult{}, s.ask(s.caller)
}
func (s scriptedCall) Result(_ context.Context, q ResultQuery) (*ResultResult, error) {
	s.message = "result " + q.TaskID + " " + q.DispatchID
	return &ResultResult{}, s.ask(s.caller)
}
func (s scriptedCall) Operation(_ context.Context, q OperationQuery) (*OperationResult, error) {
	s.message = "operation " + q.OperationID
	return &OperationResult{}, s.ask(s.caller)
}
func (s scriptedCall) Create(_ context.Context, c CreateCommand) (*CreateResult, error) {
	s.message = strings.Join([]string{"create", c.OperationID, c.ProjectID, c.ExpectedRevision, c.Message}, " ")
	return &CreateResult{TaskID: named, Accepted: true}, s.ask(s.caller)
}
func (s scriptedCall) Message(_ context.Context, c MessageCommand) (*MessageResult, error) {
	s.message = strings.Join([]string{"message", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &MessageResult{Accepted: true}, s.ask(s.caller)
}
func (s scriptedCall) Continue(_ context.Context, c ContinueCommand) (*ContinueResult, error) {
	s.message = strings.Join([]string{"continue", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &ContinueResult{Accepted: true}, s.ask(s.caller)
}
func (s scriptedCall) Stop(_ context.Context, c StopCommand) (*StopResult, error) {
	s.message = strings.Join([]string{"stop", c.OperationID, c.TaskID, c.DispatchID}, " ")
	return &StopResult{Requested: true}, s.ask(s.caller)
}

type granting struct {
	sandbox string
	err     error
	asked   int
}

func (g *granting) Current(context.Context) (*capability.HandoffGrant, error) {
	g.asked++
	if g.err != nil {
		return nil, g.err
	}
	return &capability.HandoffGrant{Sandbox: g.sandbox}, nil
}

// slotted is one slot whose lease and publication a test withdraws.
type slotted struct {
	refused, withdrawn, expired, stopped atomic.Bool
	kinds                                []string
	// asked runs while the lease is asked whether it still stands.
	asked func()
}

func (s *slotted) lease(kind string) capability.HandoffLease {
	return func(context.Context) (time.Time, func(context.Context) error, error) {
		s.kinds = append(s.kinds, kind)
		if s.refused.Load() {
			return time.Time{}, nil, task.ErrState
		}
		return time.Now().Add(20 * time.Second), func(context.Context) error {
			if s.asked != nil {
				s.asked()
			}
			if s.expired.Load() {
				return task.ErrState
			}
			return nil
		}, nil
	}
}

func (s *slotted) slot() capability.HandoffSlot {
	return capability.HandoffSlot{Project: func(context.Context, projectdomain.AgentProject) (bool, error) { return true, nil }, Read: s.lease("read"), Write: s.lease("write"), Published: func(context.Context) error {
		if s.withdrawn.Load() {
			return task.ErrState
		}
		return nil
	}, Stopped: func(context.Context) func(context.Context) bool {
		return func(context.Context) bool { return s.stopped.Load() }
	}}
}

// serving is a run over scripted operations.
type serving struct {
	*Run
	scripted *scripted
	owner    *ownerScript
	grants   *granting
	slotted  *slotted
	opens    int
	opening  error
	retired  atomic.Int32
}

// unopened opens a lifetime without ports, over which nothing is served.
func unopened() (Dependencies, error) { return Dependencies{}, nil }

func parts() RunDependencies {
	return RunDependencies{Rights: Rights{See: true}, Grants: &granting{}, Open: unopened, Budget: deadlines(), Clock: wall{}, WithDeadline: context.WithDeadline,
		Retire: func(context.Context, func(context.Context) bool) error { return nil }}
}

func served(rights Rights, ways capability.HandoffOwners) *serving {
	s := &serving{scripted: &scripted{}, owner: &ownerScript{}, grants: &granting{sandbox: "workspace-write"}, slotted: &slotted{}}
	d := parts()
	d.Rights, d.Grants, d.Ways = rights, s.grants, ways
	d.Retire = func(ctx context.Context, join func(context.Context) bool) error {
		s.retired.Add(1)
		join(ctx)
		return nil
	}
	if s.Run = NewRun(d); s.Run == nil {
		return s
	}
	s.tasks = opened(func() (tasks, error) { s.opens++; return s.scripted.For, s.opening })
	if ways != nil {
		s.owned = opened(func() (ownedTasks, error) { s.opens++; return s.owner, s.opening })
	}
	return s
}

func (s *serving) connector() *Connector { return s.Over(s.slotted.slot()) }

func (s *serving) create() error {
	_, err := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: "project", ExpectedRevision: head, Message: "do the work"})
	return err
}

func (s *serving) catalogue() error {
	_, err := s.connector().Catalogue(context.Background(), CatalogueQuery{})
	return err
}

// changes make each change of a task with what names it.
var changes = map[string]func(context.Context, *Connector) (any, error){
	"create": func(ctx context.Context, c *Connector) (any, error) {
		return c.Create(ctx, CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: "project", ExpectedRevision: head, Message: "do the work"})
	},
	"message": func(ctx context.Context, c *Connector) (any, error) {
		return c.Message(ctx, MessageCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch", Message: "go on"})
	},
	"continue": func(ctx context.Context, c *Connector) (any, error) {
		return c.Continue(ctx, ContinueCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch", Message: "go on"})
	},
	"stop": func(ctx context.Context, c *Connector) (any, error) {
		return c.Stop(ctx, StopCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch"})
	},
}

func TestNothingIsServedWithoutTheRightToSee(t *testing.T) {
	for name, rights := range map[string]Rights{"off": {}, "control alone": {Control: true}} {
		s := served(rights, nil)
		if s.Run != nil {
			t.Fatal(name, "composed")
		}
		if c := s.connector(); c.Sees() || c.Controls() || s.Owner() != nil {
			t.Fatal(name, "served")
		}
		s.Settle(context.Background())
		if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 0 || s.opens != 0 {
			t.Fatal(name, "something ran", err)
		}
	}
	if NewRun(parts()) == nil {
		t.Fatal("not composed")
	}
	for name, without := range map[string]func(*RunDependencies){
		"grants": func(d *RunDependencies) { d.Grants = nil }, "opening": func(d *RunDependencies) { d.Open = nil },
		"budget": func(d *RunDependencies) { d.Budget = nil }, "retire": func(d *RunDependencies) { d.Retire = nil },
		"clock": func(d *RunDependencies) { d.Clock = nil }, "deadline": func(d *RunDependencies) { d.WithDeadline = nil },
	} {
		d := parts()
		without(&d)
		if NewRun(d) != nil {
			t.Fatal("composed without", name)
		}
	}
}

// What the opening of the lifetime said is kept, and one without its ports serves
// nothing.
func TestAFailedOpeningIsKept(t *testing.T) {
	for name, c := range map[string]struct{ err, want error }{
		"unproved": {task.ErrState, task.ErrUnknown}, "refused": {task.ErrUnavailable, task.ErrUnavailable}, "without ports": {nil, task.ErrUnavailable},
	} {
		opens, d := 0, parts()
		d.Open, d.Ways = func() (Dependencies, error) { opens++; return Dependencies{}, c.err }, &ownerWay{}
		run := NewRun(d)
		for range 2 {
			if out, err := run.Over((&slotted{}).slot()).List(context.Background(), ListQuery{}); out != nil || err != c.want {
				t.Fatal(name, out, err)
			}
			if out, err := run.Owner().List(context.Background()); out != nil || err != c.want {
				t.Fatal(name, "owner", out, err)
			}
		}
		if opens != 2 {
			t.Fatal(name, "opened", opens)
		}
	}
}

// A lifetime that is not there is refused as any other missing port is.
func TestAnOpeningWithoutItsLifetimeServesNothing(t *testing.T) {
	d, whole := parts(), start(t).d
	whole.Lifetime = nil
	d.Rights.Control, d.Open = true, func() (Dependencies, error) { return whole, nil }
	run := NewRun(d)
	for name, change := range changes {
		if _, err := change(context.Background(), run.Over((&slotted{}).slot())); err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}

func TestEveryCallerIsAnsweredByTheOneOpening(t *testing.T) {
	opens, inside, resume := 0, make(chan struct{}), make(chan struct{})
	open := opened(func() (int, error) { opens++; close(inside); <-resume; return 7, task.ErrState })
	answered := make(chan error, 4)
	for range 4 {
		go func() {
			value, err := open()
			if value != 7 {
				err = errors.New("another answer")
			}
			answered <- err
		}()
	}
	<-inside
	close(resume)
	for range 4 {
		if err := <-answered; err != task.ErrState {
			t.Error(err)
		}
	}
	if opens != 1 {
		t.Fatal("opened", opens)
	}
}

func TestStartLaunchServesNoFurtherChanges(t *testing.T) {
	s := served(Rights{See: true, Create: true}, nil)
	c := s.connector()
	if !c.Creates() || c.Controls() || s.create() != nil {
		t.Fatal("start was not selected independently")
	}
	for _, name := range []string{"message", "continue", "stop"} {
		if _, err := changes[name](context.Background(), c); err != task.ErrUnsupported {
			t.Fatal(name, err)
		}
	}
	if s.scripted.called != 1 {
		t.Fatal(s.scripted.called)
	}
}

func TestReadLeaseCannotCarryAChangedSandbox(t *testing.T) {
	s := served(Rights{See: true, Create: true}, nil)
	s.grants.sandbox = "read-only"
	s.tasks = opened(func() (tasks, error) {
		return func(caller capability.HandoffCaller, project capability.ProjectAccess) calls {
			for _, sandbox := range []string{"read-only", "workspace-write"} {
				ok, err := project(context.Background(), projectdomain.AgentProject{Sandbox: sandbox})
				if ok != (sandbox == "read-only") || (err == nil) != ok {
					t.Fatal(sandbox, ok, err)
				}
			}
			return s.scripted.For(caller, project)
		}, nil
	})
	if err := s.create(); err != nil || !slices.Equal(s.slotted.kinds, []string{"read"}) {
		t.Fatal(err, s.slotted.kinds)
	}
}
