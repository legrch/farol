package handoff

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// ownerScript answers the owner's operations with what the test put there.
type ownerScript struct {
	rows    []handoffsvc.OwnedRow
	stopped handoffsvc.StopResult
	err     error
	stops   []handoffsvc.OwnerStop
	// bounded says whether a stop came with a deadline.
	bounded bool
}

func (o *ownerScript) List(context.Context) ([]handoffsvc.OwnedRow, error) { return o.rows, o.err }

func (o *ownerScript) Stop(ctx context.Context, c handoffsvc.OwnerStop) (*handoffsvc.StopResult, error) {
	o.stops = append(o.stops, c)
	_, o.bounded = ctx.Deadline()
	if o.err != nil {
		return nil, o.err
	}
	return &o.stopped, nil
}

type ownerRun struct {
	*run
	owned   *ownerScript
	opening error
}

func ownerComposed(rights Rights) *ownerRun {
	r := &ownerRun{run: &run{tasks: &scripted{}, grants: &granting{sandbox: "workspace-write"}, slot: &connector{}}, owned: &ownerScript{}}
	r.ingress = New(Config{Rights: rights, Grants: r.grants, Budget: deadlines(),
		Open: unopened, Ways: struct{ capability.HandoffOwners }{},
		Retire: func(ctx context.Context, join func(context.Context) bool) error {
			r.retired.Add(1)
			join(ctx)
			return nil
		}})
	r.ingress.tasks = func() (Tasks, error) { return r.tasks, nil }
	r.ingress.owned = sync.OnceValues(func() (Owned, error) { r.opened++; return r.owned, r.opening })
	return r
}

func (r *ownerRun) owner(t *testing.T, name, operation string, body any) *envelope.Outcome {
	t.Helper()
	return call(t, r.ingress.OwnerMethods(), name, operation, body, nil)
}

func press() wire.TaskHandoffStop {
	return wire.TaskHandoffStop{TaskId: "t-000000000000000000000001", DispatchId: "dispatch-1", DeadlineMillis: deadline()}
}

func millis(at string) uint64 {
	parsed, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic(err)
	}
	return uint64(parsed.UnixMilli())
}

// The connector gets nothing of the owner's, and the host pipe has it whatever
// the connector is granted.
func TestOwnerMethodsAreOfTheHostPipeAlone(t *testing.T) {
	for name, rights := range map[string]Rights{"off": {}, "see": {See: true}, "control": {See: true, Control: true}} {
		r := ownerComposed(rights)
		methods := r.ingress.OwnerMethods()
		if names := slices.Sorted(maps.Keys(methods)); !slices.Equal(names, []string{"task.owner.list", "task.owner.stop"}) {
			t.Fatal(name, names)
		}
		served := r.ingress.Methods(nil, r.slot.slot())
		for method := range served {
			if _, both := methods[method]; both {
				t.Fatal(name, "the connector has", method)
			}
		}
		if !rights.See && len(served) != 0 {
			t.Fatal(name, "the connector has methods without the right to see", served)
		}
		if !methods["task.owner.list"].Shared || !methods["task.owner.stop"].Concurrent {
			t.Fatal(name, "an owner's call holds the pipe")
		}
	}
	// Without the owner nothing changes: no right, no ingress.
	if composed(Rights{}).ingress != nil || composed(Rights{See: true}).ingress.OwnerMethods() != nil {
		t.Fatal("owner methods without an owner")
	}
}

// The answer is the example the desktop reads in its own test.
func TestOwnerListAnswersTheSharedExample(t *testing.T) {
	r := ownerComposed(Rights{})
	r.owned.rows = []handoffsvc.OwnedRow{
		{Row: handoffsvc.Row{TaskID: "t-000000000000000000000001", DispatchID: "dispatch-1", Lifecycle: task.Running, Revision: 3}, Folder: "/fixture/project",
			StartedAt: millis("2026-12-24T01:00:00Z"), SeenAt: millis("2026-12-24T01:05:00Z"), Reported: task.Completed},
		{Row: handoffsvc.Row{TaskID: "t-000000000000000000000002", Lifecycle: task.Unknown, Pending: task.Create}, Folder: "/fixture/other"},
	}
	raw, err := os.ReadFile("../../../../../../api/desktop/v1/fixtures/task-handoff.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]any
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	var got any
	out := r.owner(t, "task.owner.list", "", struct{}{})
	if out.Status != "ok" || json.Unmarshal(out.Data, &got) != nil || !reflect.DeepEqual(got, fixture["TaskHandoffOwnedList"]) {
		t.Fatal(out.Status, out.Code, string(out.Data))
	}
	r.owned.rows, r.owned.err = nil, task.ErrUnknown
	if out := r.owner(t, "task.owner.list", "", struct{}{}); out.Status != "unknown" || len(out.Data) != 0 {
		t.Fatal(out)
	}
}

func TestOwnerStopIsBoundedAndTellsItsReceipt(t *testing.T) {
	r := ownerComposed(Rights{})
	r.owned.stopped = handoffsvc.StopResult{TaskID: "t-000000000000000000000001", Requested: true, Receipt: task.Receipt{State: task.Uncertain}}
	out := r.owner(t, "task.owner.stop", "press", press())
	if out.Status != "unknown" || len(out.Data) == 0 || !r.owned.bounded ||
		!slices.Equal(r.owned.stops, []handoffsvc.OwnerStop{{OperationID: "press", TaskID: "t-000000000000000000000001", DispatchID: "dispatch-1"}}) {
		t.Fatal(out.Status, out.Code, r.owned.stops)
	}
	// No slot, lease or grant was asked.
	if len(r.slot.kinds) != 0 || r.grants.asked != 0 {
		t.Fatal("a lease or a grant was asked", r.slot.kinds, r.grants.asked)
	}
	for _, c := range []struct {
		err          error
		status, code string
	}{
		{task.ErrUnavailable, "unavailable", "TASK_UNAVAILABLE"},
		{task.ErrNotFound, "refused", "TASK_NOT_FOUND"},
		{errors.Join(task.ErrUnknown, task.ErrNotFound), "unknown", "TASK_OUTCOME_UNKNOWN"},
	} {
		r.owned.err = c.err
		if out := r.owner(t, "task.owner.stop", "press", press()); out.Status != c.status || out.Code != c.code || len(out.Data) != 0 {
			t.Fatal(c.err, out.Status, out.Code)
		}
	}
}

func TestOwnerCallsThatDoNotReadOpenNothing(t *testing.T) {
	r := ownerComposed(Rights{})
	late := press()
	late.DeadlineMillis = "1"
	for name, out := range map[string]*envelope.Outcome{
		"a list with an operation": r.owner(t, "task.owner.list", "operation", struct{}{}),
		"a stop without one":       r.owner(t, "task.owner.stop", "", press()),
		"a stop of nothing":        r.owner(t, "task.owner.stop", "press", struct{}{}),
		"a stop out of time":       r.owner(t, "task.owner.stop", "press", late),
	} {
		if out.Status == "ok" || r.opened != 0 {
			t.Fatal(name, out.Status, r.opened)
		}
	}
	// Nothing was called, so the end of the run has no lifetime to end.
	if err := r.ingress.Retire(context.Background()); err != nil || r.retired.Load() != 0 {
		t.Fatal(err, r.retired.Load())
	}
	if out := r.owner(t, "task.owner.list", "", struct{}{}); out.Status != "unavailable" || r.opened != 0 {
		t.Fatal("answered after the end", out.Status)
	}
}

func TestTheEndOfTheRunEndsWhatTheOwnerOpened(t *testing.T) {
	r := ownerComposed(Rights{})
	if out := r.owner(t, "task.owner.list", "", struct{}{}); out.Status != "ok" || r.opened != 1 {
		t.Fatal(out.Status, r.opened)
	}
	if err := r.ingress.Retire(context.Background()); err != nil || r.retired.Load() != 1 {
		t.Fatal(err, r.retired.Load())
	}
}

// What the opening of the lifetime said is kept, and one without its ports serves
// nothing.
func TestAFailedOpeningIsKept(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		status string
	}{"unproved": {task.ErrState, "unknown"}, "refused": {task.ErrUnavailable, "unavailable"}, "without ports": {nil, "unavailable"}} {
		opens := 0
		ingress := New(Config{Rights: Rights{See: true}, Grants: &granting{}, Budget: deadlines(), Ways: struct{ capability.HandoffOwners }{},
			Open:   func() (handoffsvc.Dependencies, error) { opens++; return handoffsvc.Dependencies{}, c.err },
			Retire: func(context.Context, func(context.Context) bool) error { return nil }})
		for range 2 {
			said(t, call(t, ingress.Methods(nil, (&connector{}).slot()), "task.handoff.list", "", struct{}{}, nil), c.status, map[string]string{"unknown": "TASK_OUTCOME_UNKNOWN", "unavailable": "TASK_UNAVAILABLE"}[c.status])
			if out := call(t, ingress.OwnerMethods(), "task.owner.list", "", struct{}{}, nil); out.Status != c.status {
				t.Fatal(name, out.Status, out.Code)
			}
		}
		if opens != 2 {
			t.Fatal(name, "opened", opens)
		}
	}
}

// An opening that was not plainly refused may hide what this call repeats.
func TestOwnerCallOverAnUnprovedOpeningIsUnknown(t *testing.T) {
	r := ownerComposed(Rights{})
	r.opening = errors.New("journal said nothing")
	if out := r.owner(t, "task.owner.stop", "press", press()); out.Status != "unknown" || len(r.owned.stops) != 0 {
		t.Fatal(out.Status, out.Code)
	}
}
