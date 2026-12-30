package profile

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestContinueSelectsTheNextScopeOfACompletedDispatchOnce(t *testing.T) {
	f := newSelectorFixture(t)
	handle, _ := f.completed(t)
	f.onPublish = f.settleNext
	out, err := f.follow(handle)
	if err != nil {
		t.Fatal(err)
	}
	first, next := f.selector.turns[handle].turn, f.selector.turns[out.HandleID].turn
	want := first.Scope
	want.TaskEpoch, want.TurnID = 2, next.Scope.TurnID
	if next.Scope != want || next.Scope.TurnID == first.Scope.TurnID {
		t.Fatal("follow-up changed original identity", next.Scope)
	}
	_, err = f.follow(handle)
	wantClassified(t, err, task.ErrState)
}

func TestContinueRefusals(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		change func(*selectorFixture, *fixtureRoute, *ContinueCommand)
		cause  error
		code   string
		raw    error
	}{
		"handle-id":   {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.HandleID = "" }, task.ErrInvalid, "", nil},
		"dispatch-id": {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.DispatchID = "" }, task.ErrInvalid, "", nil},
		"chat-id":     {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.ChatHandle = "" }, task.ErrInvalid, "", nil},
		"handle":      {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.HandleID = "other" }, task.ErrState, "", nil},
		"chat":        {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.ChatHandle = "other" }, task.ErrIdentity, "", nil},
		"overflow": {func(f *selectorFixture, _ *fixtureRoute, c *ContinueCommand) {
			f.selector.turns[c.HandleID].turn.Scope.TaskEpoch = ^uint64(0)
		}, task.ErrState, "", nil},
		"unqualified": {func(f *selectorFixture, _ *fixtureRoute, c *ContinueCommand) {
			f.selector.turns[c.HandleID].turn.Selection = fixtureSelection{binding: fixtureBinding()}
		}, task.ErrUnsupported, "", nil},
		"grant":    {func(f *selectorFixture, _ *fixtureRoute, _ *ContinueCommand) { f.authority.recheck = broken }, broken, "", nil},
		"read":     {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) { r.errs["read"] = broken }, broken, "", nil},
		"no-state": {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) { r.state = nil }, task.ErrNotFound, "", nil},
		"pending":  {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) { r.state.Pending = "open" }, task.ErrUnknown, "", nil},
		"dispatch": {func(_ *selectorFixture, _ *fixtureRoute, c *ContinueCommand) { c.DispatchID = "other" }, task.ErrIdentity, "", nil},
		"running":  {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) { r.state.Task.Lifecycle = task.Running }, task.ErrState, "", nil},
		"open": {func(_ *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			r.state.Task.Admission.State = task.AdmissionActive
		}, task.ErrState, "", nil},
		"known-unreadable": {func(f *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			f.unreadable, r.errs["read"] = true, broken
		}, nil, "TASK_RUNTIME_UNAVAILABLE", nil},
		"identity": {func(f *selectorFixture, _ *fixtureRoute, _ *ContinueCommand) { f.idErr = broken }, nil, "TASK_RUNTIME_UNAVAILABLE", nil},
		"surface":  {func(f *selectorFixture, _ *fixtureRoute, _ *ContinueCommand) { f.refused = broken }, nil, "", broken},
		"moved": {func(f *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			f.onPublish = func() { f.settleNext(); r.state.Revision++ }
		}, task.ErrUnknown, "", nil},
		"unreadable": {func(f *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			f.onPublish = func() { f.settleNext(); r.errs["read"] = broken }
		}, task.ErrUnknown, "", nil},
		"closed-after": {func(f *selectorFixture, r *fixtureRoute, _ *ContinueCommand) {
			reads := 0
			f.onRead = func() {
				if reads++; reads == 2 {
					f.closed.Store(true)
				}
			}
		}, task.ErrUnknown, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSelectorFixture(t)
			handle, route := f.completed(t)
			command := ContinueCommand{HandleID: handle, DispatchID: "dispatch", ChatHandle: "chat"}
			c.change(f, route, &command)
			out, err := f.selector.Continue(context.Background(), command)
			if out != nil {
				t.Fatal("unqualified scope published", out)
			}
			switch {
			case c.raw != nil:
				if err != c.raw {
					t.Fatal(err)
				}
			case c.code != "":
				wantCode(t, err, c.code)
			default:
				wantClassified(t, err, c.cause)
			}
			if record := f.selector.turns[handle]; record.advanced || record.selecting {
				t.Fatal("failed follow-up consumed the original address")
			}
			if f.selector.turns[handle].route != repo.SelectedJournal(route) {
				t.Fatal("failed follow-up replaced the original route")
			}
		})
	}
}

func TestContinueRunsOneAtATimePerAddress(t *testing.T) {
	f := newSelectorFixture(t)
	handle, _ := f.completed(t)
	var nested error
	f.onPublish = func() {
		f.settleNext()
		f.onPublish = nil
		_, nested = f.follow(handle)
	}
	if _, err := f.follow(handle); err != nil {
		t.Fatal(err)
	}
	wantClassified(t, nested, task.ErrState)
	if len(f.published) != 2 {
		t.Fatal("concurrent selection duplicated a facade")
	}
}

func TestContinueRebindsOnlyTheParentOfACurrentSelection(t *testing.T) {
	f := newSelectorFixture(t)
	in := f.turn()
	out, err := f.selector.Current(context.Background(), CurrentCommand{Selection: in.Selection, ChatHandle: "chat", Parent: in.Parent, Authority: func() (client.ProfileAuthority, error) { return f.authority, nil }})
	if err != nil {
		t.Fatal(err)
	}
	f.settle(f.routes[0], f.published[0])
	f.onPublish = f.settleNext
	next, err := f.follow(out.HandleID)
	if err != nil {
		t.Fatal(err)
	}
	first := f.selector.turns[out.HandleID].turn.Authority.(*Source)
	renewed := f.selector.turns[next.HandleID].turn.Authority.(*Source)
	if first == renewed || first.selection != renewed.selection || first.parent == renewed.parent {
		t.Fatal("follow-up kept a stale parent or replaced the grant")
	}
}

func TestTurnsListsOnlyIssuedAddresses(t *testing.T) {
	f := newSelectorFixture(t)
	handle, _ := f.completed(t)
	f.onPublish = f.settleNext
	reads := 0
	// The surface holds the next facade before the journal recheck completes.
	f.onRead = func() {
		reads++
		if reads == 2 {
			f.selector.d.Gate.Lock()
			defer f.selector.d.Gate.Unlock()
			prior := f.selector.turns[handle]
			if len(f.published) != 2 || !prior.selecting || prior.advanced {
				t.Fatal("follow-up committed before the final read")
			}
		}
	}
	out, err := f.follow(handle)
	if err != nil {
		t.Fatal(err)
	}
	if reads != 2 || !f.selector.turns[handle].advanced || out.HandleID == handle || len(f.selector.turns) != 2 {
		t.Fatal("follow-up did not advance exactly once", reads, out)
	}
	if next := f.selector.turns[out.HandleID]; next == nil || next.route != f.routes[1] || next.turn.Scope != f.published[1].Scope {
		t.Fatal("issued address lost its selected route or scope")
	}
}

// settleNext keeps the follow-up's route answering with the original state.
func (f *selectorFixture) settleNext() {
	f.settle(f.routes[len(f.routes)-1], f.published[len(f.published)-1])
}
