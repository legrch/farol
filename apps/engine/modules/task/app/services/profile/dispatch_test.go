package profile

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// dispatchFixture leaves one retained turn whose journal holds the exact pending
// operation the hook is called with.
func dispatchFixture(t *testing.T, action task.Action) (*fixture, *fixtureRoute, task.Intent) {
	t.Helper()
	f := newFixture(t)
	in := f.turn()
	route := f.selected(t, in)
	b := in.Scope
	intent := task.Intent{OperationID: "operation", TaskID: b.TaskID, Action: action, Binding: fixtureBinding(), Parent: in.Parent,
		Admission: task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID},
		Expected:  task.Reference{ThreadID: "thread", TurnID: "provider-turn"}}
	route.op = &repo.Operation{Intent: intent}
	current := b
	route.current = &current
	route.state = &repo.Snapshot{Pending: intent.OperationID, Task: task.Task{ID: intent.TaskID, Binding: intent.Binding, Parent: intent.Parent, Reference: intent.Expected, Lifecycle: task.Running, Admission: task.ExecutionAdmission{Binding: intent.Admission, State: task.AdmissionActive}}}
	f.calls = nil
	return f, route, intent
}

// The route answers from memory after the parent read, the last wait.
func TestRecheckDispatchOrderEndsWithTheParentRead(t *testing.T) {
	for action, want := range map[task.Action]string{
		task.Create:   "lookup recheck current delegated-parent parent sendable",
		task.Continue: "lookup recheck current delegated-parent parent sendable",
		task.Message:  "lookup read recheck current delegated-parent parent sendable",
	} {
		f, _, intent := dispatchFixture(t, action)
		if err := f.dispatch(context.Background(), intent); err != nil {
			t.Fatal(action, err)
		}
		if f.asked != action {
			t.Fatal(action, "route asked about", f.asked)
		}
		if got := strings.Join(f.calls, " "); got != want {
			t.Fatal(action, "order", got)
		}
	}
}

func TestRecheckDispatchStopsAtTheFirstRefusal(t *testing.T) {
	broken := errors.New("broken")
	cases := []struct {
		name, calls string
		want        error
		change      func(*fixture, *fixtureRoute, *task.Intent)
	}{
		{"closed", "", task.ErrUnavailable, func(f *fixture, _ *fixtureRoute, _ *task.Intent) { f.closed.Store(true) }},
		{"binding", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Binding.Model = "other" }},
		{"parent-identity", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Parent.TurnID = "other" }},
		{"admission", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Admission.TaskID = "other" }},
		{"action", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Action = "cancel" }},
		{"scope", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Admission.TurnID = "other" }},
		{"lookup", "lookup", broken, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.errs["lookup"] = broken }},
		{"absent", "lookup", task.ErrUnknown, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.op = nil }},
		{"settled", "lookup", task.ErrUnknown, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.op.Settled = true }},
		{"changed", "lookup", task.ErrUnknown, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Digest = "other" }},
		{"read", "lookup read", broken, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.errs["read"] = broken }},
		{"no-state", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state = nil }},
		{"pending", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state.Pending = "other" }},
		{"completed", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Lifecycle = task.Completed }},
		{"cancelling", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.CancelRequested = true }},
		{"reference", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Reference.TurnID = "other" }},
		{"revoked", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task.Admission.State = task.AdmissionRevoked
		}},
		{"authority", "lookup read recheck", broken, func(f *fixture, _ *fixtureRoute, _ *task.Intent) { f.authority.recheck = broken }},
		{"route", "lookup read recheck current", broken, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.errs["current"] = broken }},
		{"superseded", "lookup read recheck current", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.current.TaskEpoch++ }},
		{"withdrawn", "lookup read recheck current", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.current = nil }},
		{"delegated-parent", "lookup read recheck current delegated-parent", broken, func(f *fixture, _ *fixtureRoute, _ *task.Intent) { f.authority.parent = broken }},
		{"parent", "lookup read recheck current delegated-parent parent", broken, func(f *fixture, _ *fixtureRoute, _ *task.Intent) { f.parentErr = broken }},
		{"closed-last", "lookup read recheck current delegated-parent parent", task.ErrUnavailable, func(f *fixture, _ *fixtureRoute, _ *task.Intent) {
			f.onParent = func() { f.closed.Store(true) }
		}},
		{"route-unsendable", "lookup read recheck current delegated-parent parent sendable", broken, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.errs["sendable"] = broken }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, route, intent := dispatchFixture(t, task.Message)
			c.change(f, route, &intent)
			if err := f.dispatch(context.Background(), intent); err != c.want {
				t.Fatal(err, "want", c.want)
			}
			if got := strings.Join(f.calls, " "); got != c.calls {
				t.Fatal("order", got)
			}
		})
	}
}
