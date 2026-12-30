package profile

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSelectRefusesInOrderBeforeAnyOwnerOrClient(t *testing.T) {
	broken := errors.New("broken")
	cases := []struct {
		name, code string
		change     func(*fixture, *capability.ProfileTurn)
	}{
		{"scope", "TASK_RUNTIME_INPUT_INVALID", func(_ *fixture, in *capability.ProfileTurn) { in.Scope.TaskEpoch = 0 }},
		{"selection", "TASK_RUNTIME_INPUT_INVALID", func(_ *fixture, in *capability.ProfileTurn) { in.Selection = nil }},
		{"typed-nil selection", "TASK_RUNTIME_INPUT_INVALID", func(_ *fixture, in *capability.ProfileTurn) { in.Selection = (*fixtureSelection)(nil) }},
		{"binding", "TASK_RUNTIME_INPUT_INVALID", func(_ *fixture, in *capability.ProfileTurn) { in.Selection = fixtureSelection{} }},
		{"provider", "TASK_RUNTIME_INPUT_INVALID", func(_ *fixture, in *capability.ProfileTurn) {
			b := fixtureBinding()
			b.Provider = task.Claude
			in.Selection = fixtureSelection{binding: b}
		}},
		{"authority", "TASK_RUNTIME_INPUT_INVALID", func(_ *fixture, in *capability.ProfileTurn) { in.Authority = nil }},
		{"parent-thread", "TASK_RUNTIME_INPUT_INVALID", func(_ *fixture, in *capability.ProfileTurn) { in.Parent.ThreadID = "" }},
		{"parent-turn", "TASK_RUNTIME_INPUT_INVALID", func(_ *fixture, in *capability.ProfileTurn) { in.Parent.TurnID = "" }},
		{"owner", "TASK_RUNTIME_IDENTITY_MISMATCH", func(_ *fixture, in *capability.ProfileTurn) { in.Scope.OwnerID = "other" }},
		{"profile", "TASK_RUNTIME_IDENTITY_MISMATCH", func(_ *fixture, in *capability.ProfileTurn) {
			b := fixtureBinding()
			b.ProfileID = "other"
			in.Selection = fixtureSelection{binding: b}
		}},
		{"unbound", "TASK_RUNTIME_IDENTITY_MISMATCH", func(f *fixture, _ *capability.ProfileTurn) { f.bound = false }},
		{"chat", "TASK_RUNTIME_IDENTITY_MISMATCH", func(_ *fixture, in *capability.ProfileTurn) { in.ChatHandle = "missing" }},
		{"admission", "TASK_RUNTIME_AUTHORITY_UNAVAILABLE", func(f *fixture, _ *capability.ProfileTurn) {
			chat := f.chats["chat"]
			chat.Admission = func() (func(task.Parent) (peer.ProfileParent, error), error) { return nil, broken }
			f.chats["chat"] = chat
		}},
		{"peer", "classified", func(f *fixture, _ *capability.ProfileTurn) {
			chat := f.chats["chat"]
			chat.Admission = func() (func(task.Parent) (peer.ProfileParent, error), error) {
				return func(task.Parent) (peer.ProfileParent, error) { return nil, broken }, nil
			}
			f.chats["chat"] = chat
		}},
		{"parent-current", "classified", func(f *fixture, _ *capability.ProfileTurn) { f.parentErr = broken }},
		{"owner-open", "classified", func(f *fixture, _ *capability.ProfileTurn) { f.ownerErr = broken }},
		{"client-open", "classified", func(f *fixture, _ *capability.ProfileTurn) {
			f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) { return c, broken }
		}},
		{"client-absent", "TASK_RUNTIME_OWNER_UNAVAILABLE", func(f *fixture, _ *capability.ProfileTurn) {
			f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return nil, nil }
		}},
		{"route", "classified", func(f *fixture, _ *capability.ProfileTurn) { f.routeErr = broken }},
		{"journal-unreadable", "TASK_RUNTIME_UNAVAILABLE", func(f *fixture, _ *capability.ProfileTurn) { f.unreadable = true }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			in := f.turn()
			c.change(f, &in)
			out, err := f.selection(in).Select(context.Background(), SelectCommand{})
			if out != nil {
				t.Fatal("refused selection returned a result")
			}
			wantCode(t, err, c.code)
			if got := f.retained(t); got.Tasks != 0 || got.Routes != 0 || len(got.Clients) != 0 {
				t.Fatal("refused selection was retained", got)
			}
		})
	}
	var absent *Service
	if out, err := (Selection{Lifetime: absent}).Select(context.Background(), SelectCommand{}); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}

func TestSelectRegistersOnlyAfterTheRuntimeWasBuilt(t *testing.T) {
	f := newFixture(t)
	refused := errors.New("composition refused")
	command := f.selection(f.turn())
	command.Build = func(route repo.SelectedJournal, client clientport.ProfileClient, delegated peer.Authority) (any, error) {
		f.held()
		if route == nil || client != clientport.ProfileClient(f.opened[0]) || delegated == nil {
			t.Fatal("runtime composed over other handles")
		}
		return nil, refused
	}
	if out, err := command.Select(context.Background(), SelectCommand{}); out != nil || err != refused {
		t.Fatal("composition refusal replaced", out, err)
	}
	if got := f.retained(t, "task"); got.Tasks != 0 || got.Routes != 0 || len(got.Clients) != 0 || got.Selected["task"] != nil {
		t.Fatal("turn registered without its runtime", got)
	}
}

func TestSelectOverAnUnreadableJournalOpensAndReleasesNothing(t *testing.T) {
	f := newFixture(t)
	f.unreadable = true
	in := f.turn()
	out, err := f.selection(in).Select(context.Background(), SelectCommand{})
	if out != nil {
		t.Fatal("handle that can never work")
	}
	wantCode(t, err, "TASK_RUNTIME_UNAVAILABLE")
	if f.owners != 0 || len(f.opened) != 0 {
		t.Fatal("owner or client opened", f.owners, len(f.opened))
	}
	f.unreadable = false
	route := f.selected(t, in)
	f.unreadable = true
	next := in
	next.Scope.TaskEpoch, next.Scope.TurnID = 2, "follow"
	_, err = f.selection(next).Select(context.Background(), SelectCommand{})
	wantCode(t, err, "TASK_RUNTIME_UNAVAILABLE")
	if got := f.retained(t); got.Routes != 1 || got.Tasks != 1 || len(got.Clients) != 1 || route.fenced.Load() != 0 || len(f.events) != 0 {
		t.Fatal("refusal changed what may be in use", got, f.events)
	}
}

func TestSelectKeepsOneOwnerAndOriginalClientForExactSelection(t *testing.T) {
	f := newFixture(t)
	first := f.turn()
	route := f.selected(t, first)
	second := first
	second.Scope.TaskEpoch, second.Scope.TurnID = 2, "follow"
	f.selected(t, second)
	got := f.retained(t, "task", "other")
	record := got.Selected["task"]
	if f.owners != 1 || len(f.opened) != 1 || got.Tasks != 1 || got.Routes != 2 || record == nil || len(record.Turns) != 2 || len(got.Selected) != 1 {
		t.Fatal("follow-up replaced the original owner or client", got)
	}
	client := clientport.ProfileClient(f.opened[0])
	if f.service.tasks["task"].client != client || f.service.clients[client].purpose != "task" || record.Binding != fixtureBinding() || record.Parent != first.Parent {
		t.Fatal("original identity lost", record)
	}
	if turn := f.service.tasks["task"].turns[first.Scope]; turn.route != repo.SelectedJournal(route) || turn.control != any(route) || record.Turns[first.Scope] != "chat" || turn.authority.parent == nil {
		t.Fatal("turn association lost", turn)
	}
	// The client is identified by the original object: an equal selection for
	// another Task still opens its own.
	for name, change := range map[string]func(*capability.ProfileTurn){
		"selection": func(in *capability.ProfileTurn) {
			in.Selection = fixtureSelection{binding: fixtureBinding(), follows: true, socket: "other"}
		},
		"followup":  func(in *capability.ProfileTurn) { in.Selection = fixtureSelection{binding: fixtureBinding()} },
		"parent":    func(in *capability.ProfileTurn) { in.Parent.TurnID = "other" },
		"duplicate": func(in *capability.ProfileTurn) { *in = first },
	} {
		in := first
		in.Scope.TaskEpoch, in.Scope.TurnID = 3, "third"
		change(&in)
		_, err := f.selection(in).Select(context.Background(), SelectCommand{})
		wantCode(t, err, "TASK_RUNTIME_IDENTITY_MISMATCH")
		if f.retained(t).Routes != 2 {
			t.Fatal(name, "substitution retained")
		}
	}
	other := first
	other.Scope.TaskID = "other"
	f.selected(t, other)
	if f.owners != 2 || len(f.opened) != 2 {
		t.Fatal("tasks shared an owner or client")
	}
	// A factory that hands back an already owned client is refused.
	f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return f.opened[0], nil }
	third := first
	third.Scope.TaskID = "third"
	_, err := f.selection(third).Select(context.Background(), SelectCommand{})
	wantCode(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
}

func TestSelectDispatchHookBelongsToItsTask(t *testing.T) {
	f := newFixture(t)
	f.selected(t, f.turn())
	if err := f.dispatch(context.Background(), task.Intent{TaskID: "other"}); err != task.ErrIdentity {
		t.Fatal("another Task's intent crossed the client", err)
	}
	f.calls = nil
	if err := f.grant(context.Background(), fixtureBinding()); err != nil || len(f.calls) != 1 || f.calls[0] != "recheck" {
		t.Fatal("client grant is not the first selected authority", err, f.calls)
	}
}

func TestSelectHoldsRouteAndTaskBounds(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for n := range maxTasks {
		in := f.turn()
		in.Scope.TaskID = "task-" + strconv.Itoa(n)
		f.selected(t, in)
	}
	beyond := f.turn()
	beyond.Scope.TaskID = "beyond"
	_, err := f.selection(beyond).Select(ctx, SelectCommand{})
	wantCode(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	for n := maxTasks; n < maxRoutes; n++ {
		in := f.turn()
		in.Scope.TaskID, in.Scope.TurnID = "task-0", "turn-"+strconv.Itoa(n)
		f.selected(t, in)
	}
	overflow := f.turn()
	overflow.Scope.TaskID, overflow.Scope.TurnID = "task-0", "overflow"
	_, err = f.selection(overflow).Select(ctx, SelectCommand{})
	wantCode(t, err, "TASK_RUNTIME_UNAVAILABLE")
	got := f.retained(t)
	if got.Tasks != 1024 || got.Routes != 4096 || len(f.opened) != 1024 {
		t.Fatal("bounds changed", got.Tasks, got.Routes, len(f.opened))
	}
}

func TestSelectRefusesAClosedLifetimeAfterTheParentRead(t *testing.T) {
	f := newFixture(t)
	f.onParent = func() { f.closed.Store(true) }
	_, err := f.selection(f.turn()).Select(context.Background(), SelectCommand{})
	wantCode(t, err, "TASK_RUNTIME_UNAVAILABLE")
	if len(f.opened) != 0 {
		t.Fatal("client built for a closed lifetime")
	}
}

// Nobody but Select holds a client it has not registered yet, so it closes it on
// every way out, and only there.
func TestSelectClosesTheClientOfATurnItDoesNotRegister(t *testing.T) {
	refused := errors.New("composition refused")
	for _, fault := range []string{"open", "route", "build", "build-cancelled", "build-panic"} {
		t.Run(fault, func(t *testing.T) {
			f := newFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			command := f.selection(f.turn())
			command.Build = func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority) (any, error) {
				if fault == "build-panic" {
					panic(refused)
				}
				if fault == "build-cancelled" {
					cancel()
				}
				return nil, refused
			}
			if fault == "open" {
				f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) { return c, refused }
			}
			if fault == "route" {
				f.routeErr = refused
			}
			var panicked any
			var err error
			func() {
				defer func() { panicked = recover() }()
				_, err = command.Select(ctx, SelectCommand{})
			}()
			switch fault {
			case "build-panic":
				if panicked != refused {
					t.Fatal("panic of Build changed", panicked)
				}
			case "open", "route":
				wantCode(t, err, "classified")
			default:
				if err != refused || panicked != nil {
					t.Fatal("refusal replaced", err, panicked)
				}
			}
			if len(f.opened) != 1 || f.opened[0].closes != 1 || f.opened[0].abandoned {
				t.Fatal("the unregistered client was not closed once", len(f.opened))
			}
			if _, err := f.service.Close(context.Background(), CloseCommand{}); err != nil || f.opened[0].closes != 1 {
				t.Fatal("closed again", err, f.opened[0].closes)
			}
		})
	}
}

func TestSelectNeverClosesARegisteredClient(t *testing.T) {
	f := newFixture(t)
	refused := errors.New("composition refused")
	f.selected(t, f.turn())
	followUp := f.turn()
	followUp.Scope.TaskEpoch, followUp.Scope.TurnID = 2, "follow"
	command := f.selection(followUp)
	command.Build = func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority) (any, error) {
		return nil, refused
	}
	if _, err := command.Select(context.Background(), SelectCommand{}); err != refused {
		t.Fatal(err)
	}
	f.routeErr = refused
	_, err := f.selection(followUp).Select(context.Background(), SelectCommand{})
	wantCode(t, err, "classified")
	f.routeErr = nil
	// A factory that hands back the first task's client is refused, and the
	// client stays with that task.
	f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return f.opened[0], nil }
	other := f.turn()
	other.Scope.TaskID = "other"
	_, err = f.selection(other).Select(context.Background(), SelectCommand{})
	wantCode(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	if f.opened[0].closes != 0 {
		t.Fatal("a registered client was closed")
	}
}

// A failed close is kept like any other: the lifetime's Close reports it and
// does not try again.
func TestSelectKeepsTheFailedCloseForClose(t *testing.T) {
	f := newFixture(t)
	refused, stuck := errors.New("composition refused"), errors.New("client would not close")
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) {
		c.(*fixtureClient).err = stuck
		return c, nil
	}
	command := f.selection(f.turn())
	command.Build = func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority) (any, error) {
		return nil, refused
	}
	if _, err := command.Select(context.Background(), SelectCommand{}); err != refused {
		t.Fatal("the close failure replaced the refusal", err)
	}
	for range 2 {
		if out, err := f.service.Close(context.Background(), CloseCommand{}); out != nil || !errors.Is(err, stuck) {
			t.Fatal("the failed close was forgotten", out, err)
		}
	}
	if f.opened[0].closes != 1 {
		t.Fatal("the close was repeated", f.opened[0].closes)
	}
}
