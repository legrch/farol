package profile

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestEachPhysicalWriteChecksTheCallerEvenAfterTheFirstPassed(t *testing.T) {
	f := newHandoffFixture(t)
	err := f.boundary(t, task.Create, func(_ *fixtureRoute, _ *task.Intent) {
		dispatch := f.dispatch
		f.dispatch = func(ctx context.Context, intent task.Intent) error {
			if err := dispatch(ctx, intent); err != nil {
				t.Fatal(err)
			}
			if f.profile.unsent(intent.TaskID, intent.OperationID) {
				t.Fatal("first write not recorded")
			}
			f.caller = domain.ErrUnavailable
			return dispatch(ctx, intent)
		}
	})
	if err != domain.ErrUnavailable || strings.Count(strings.Join(f.calls, " "), "sendable") != 1 {
		t.Fatal(err, f.calls)
	}
}

func TestHandoffOldClientCannotDispatchForNewRun(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("prior"), task.Create); err != nil {
		t.Fatal(err)
	}
	old := f.dispatch
	if err := f.boundary(t, task.Message, func(_ *fixtureRoute, _ *task.Intent) { f.dispatch = old }); err != domain.ErrIdentity {
		t.Fatal("previous task's client crossed the write boundary", err)
	}
}

// The caller of a task is asked last before the route answers from memory. A
// stop has already revoked the admission that WithCurrent would ask for.
func TestRecheckDispatchAsksTheCallerOfAParentlessTaskLast(t *testing.T) {
	for action, want := range map[task.Action]string{
		task.Create:   "lookup recheck caller current caller sendable",
		task.Continue: "lookup recheck caller current caller sendable",
		task.Message:  "lookup read recheck caller current caller sendable",
		task.Cancel:   "lookup read recheck caller caller sendable",
	} {
		f := newHandoffFixture(t)
		if err := f.boundary(t, action, nil); err != nil {
			t.Fatal(action, err)
		}
		if got := strings.Join(f.calls, " "); got != want || f.asked != action {
			t.Fatal(action, "order", got, f.asked)
		}
	}
}

// Stall the last caller read while another operation takes the lifetime gate.
// Neither a refusal nor an allowed write should need the gate to finish.
func TestDispatchFinishesWithTheProfileGateHeld(t *testing.T) {
	for _, cut := range []string{"caller", "journal", "allowed"} {
		t.Run(cut, func(t *testing.T) {
			f := newHandoffFixture(t)
			writes := 0
			err := f.boundary(t, task.Create, func(route *fixtureRoute, _ *task.Intent) {
				checking, resume := make(chan struct{}), make(chan struct{})
				checks := 0
				f.profile.callers["operation"] = func(context.Context) error {
					checks++
					if checks == 2 {
						close(checking)
						<-resume
					}
					return f.caller
				}
				dispatch := f.dispatch
				f.dispatch = func(ctx context.Context, intent task.Intent) error {
					// Use a separate gate so the fixture can still log port calls.
					var gate sync.Mutex
					f.profile.d.Gate = &gate
					done := make(chan error, 1)
					go func() { done <- dispatch(ctx, intent) }()
					select {
					case <-checking:
					case err := <-done:
						t.Fatalf("missed the final caller check: %v", err)
					}
					gate.Lock()
					switch cut {
					case "caller":
						f.caller = domain.ErrUnavailable
					case "journal":
						route.errs["sendable"] = domain.ErrUnavailable
					}
					close(resume)
					select {
					case err := <-done:
						gate.Unlock()
						if err == nil {
							writes++
						}
						return err
					case <-time.After(2 * time.Second):
						gate.Unlock()
						t.Error("dispatch waited on the profile gate after the caller check")
						return <-done
					}
				}
			})
			if cut == "allowed" {
				if err != nil || writes != 1 {
					t.Fatal(err, writes)
				}
			} else if err != domain.ErrUnavailable || writes != 0 {
				t.Fatal(err, writes)
			}
		})
	}
}

func TestRecheckDispatchOfAParentlessTaskRefuses(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		want   error
		change func(*handoffFixture, *fixtureRoute, *task.Intent)
	}{
		"caller-withdrawn": {broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.caller = broken }},
		"caller-missing": {domain.ErrUnavailable, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) {
			delete(f.profile.callers, "operation")
		}},
		"grant-withdrawn": {broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.authority.recheck = broken }},
		"foreign-parent": {domain.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) {
			i.Parent = task.Parent{
				ThreadID: "a",
				TurnID:   "b",
			}
		}},
		"not-pending": {domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Pending = "other" }},
		"ended": {domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Run.Lifecycle = task.Completed })
		}},
		"other-turn": {domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Run.Reference.TurnID = "other" })
		}},
		"other-dispatch": {domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Run.DispatchID = "other" })
		}},
		"still-active": {domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Admission.State = task.AdmissionActive })
		}},
		"unsendable": {broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["sendable"] = broken }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHandoffFixture(t)
			if err := f.boundary(t, task.Cancel, func(r *fixtureRoute, i *task.Intent) { c.change(f, r, i) }); err != c.want {
				t.Fatal(err, "want", c.want)
			}
		})
	}
}

// The whole refusal table of the write boundary, for every action a handoff
// writes: what each one asks before it refuses, and that it asks nothing after.
func TestRecheckDispatchOfAParentlessTaskStopsAtTheFirstRefusal(t *testing.T) {
	broken := errors.New("broken")
	every := []task.Action{task.Create, task.Continue, task.Message, task.Cancel}
	controls, admitting := []task.Action{task.Message, task.Cancel}, []task.Action{task.Create, task.Continue, task.Message}
	// The order each action crosses the ports in, when nothing refuses.
	order := map[task.Action]string{
		task.Create:   "lookup recheck caller current caller sendable",
		task.Continue: "lookup recheck caller current caller sendable",
		task.Message:  "lookup read recheck caller current caller sendable",
		task.Cancel:   "lookup read recheck caller caller sendable",
	}
	type change = func(*handoffFixture, *fixtureRoute, *task.Intent)
	for _, c := range []struct {
		name    string
		actions []task.Action
		// until is the last port asked, and nth which of its calls that is.
		until  string
		nth    int
		want   error
		change change
	}{
		{"closed", every, "", 0, domain.ErrUnavailable, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.closed.Store(true) }},
		{"binding", every, "", 0, domain.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Binding.Model = "other" }},
		{"parent-identity", every, "", 0, domain.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) {
			i.Parent = task.Parent{
				ThreadID: "a",
				TurnID:   "b",
			}
		}},
		{"admission", every, "", 0, domain.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Admission.TaskID = "other" }},
		{"action", every, "", 0, domain.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Action = task.Resume }},
		{"scope", every, "", 0, domain.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Admission.TurnID = "other" }},
		{"operation", every, "", 0, domain.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.OperationID = "other" }},
		{"lookup", every, "lookup", 1, broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["lookup"] = broken }},
		{"absent", every, "lookup", 1, domain.ErrUnknown, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.op = nil }},
		{"settled", every, "lookup", 1, domain.ErrUnknown, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.op.Settled = true }},
		{"changed", every, "lookup", 1, domain.ErrUnknown, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Digest = "other" }},
		{"read", controls, "read", 1, broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["read"] = broken }},
		{"no-state", controls, "read", 1, domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state = nil }},
		{"pending", controls, "read", 1, domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Pending = "other" }},
		{"completed", controls, "read", 1, domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Run.Lifecycle = task.Completed })
		}},
		{"cancelling", controls, "read", 1, domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Run.CancelRequested = true })
		}},
		{"reference", controls, "read", 1, domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Run.Reference.TurnID = "other" })
		}},
		{"admission-state", controls, "read", 1, domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, i *task.Intent) {
			r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Admission.State = task.AdmissionRevoked })
			if i.Action == task.Cancel {
				r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Admission.State = task.AdmissionActive })
			}
		}},
		{"other-dispatch", []task.Action{task.Cancel}, "read", 1, domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task = revised(t, r.state.Task, func(v *task.Stored) { v.Run.DispatchID = "other" })
		}},
		{"authority", every, "recheck", 1, broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.authority.recheck = broken }},
		{"caller", every, "caller", 1, broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.caller = broken }},
		{"caller-missing", every, "recheck", 1, domain.ErrUnavailable, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) {
			delete(f.profile.callers, "operation")
		}},
		{"route", admitting, "current", 1, broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["current"] = broken }},
		{"superseded", admitting, "current", 1, domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.current.TaskEpoch++ }},
		{"withdrawn", admitting, "current", 1, domain.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.current = nil }},
		{"last-caller", every, "caller", 2, broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) {
			asked := 0
			f.profile.callers["operation"] = func(context.Context) error {
				f.log("caller")
				if asked++; asked == 2 {
					return broken
				}
				return nil
			}
		}},
		{"closed-last", every, "caller", 2, domain.ErrUnavailable, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) {
			asked := 0
			f.profile.callers["operation"] = func(context.Context) error {
				f.log("caller")
				if asked++; asked == 2 {
					f.closed.Store(true)
				}
				return nil
			}
		}},
		{"route-unsendable", every, "sendable", 1, broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["sendable"] = broken }},
	} {
		for _, action := range c.actions {
			t.Run(c.name+"/"+string(action), func(t *testing.T) {
				f := newHandoffFixture(t)
				err := f.boundary(t, action, func(r *fixtureRoute, i *task.Intent) { c.change(f, r, i) })
				if err != c.want {
					t.Fatal(err, "want", c.want)
				}
				var asked []string
				for left, calls := c.nth, strings.Fields(order[action]); left > 0 && len(calls) > 0; calls = calls[1:] {
					asked = append(asked, calls[0])
					if calls[0] == c.until {
						left--
					}
				}
				if got, want := strings.Join(f.calls, " "), strings.Join(asked, " "); got != want {
					t.Fatalf("order %q, want %q", got, want)
				}
			})
		}
	}
}
