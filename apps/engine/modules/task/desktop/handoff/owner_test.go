package handoff

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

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
}

func (o *ownerScript) List(context.Context) ([]handoffsvc.OwnedRow, error) { return o.rows, o.err }

func (o *ownerScript) Stop(_ context.Context, c handoffsvc.OwnerStop) (*handoffsvc.StopResult, error) {
	o.stops = append(o.stops, c)
	if o.err != nil {
		return nil, o.err
	}
	return &o.stopped, nil
}

func owner(t *testing.T, owned Owned, name, operation string, body any) *envelope.Outcome {
	t.Helper()
	return call(t, OwnerMethods(owned), name, operation, body, nil)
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

// The connector gets nothing of the owner's.
func TestOwnerMethodsAreOfTheHostPipeAlone(t *testing.T) {
	owned := OwnerMethods(&ownerScript{})
	if names := slices.Sorted(maps.Keys(owned)); !slices.Equal(names, []string{"task.owner.list", "task.owner.stop"}) {
		t.Fatal(names)
	}
	for method := range methods(&scripted{}) {
		if _, both := owned[method]; both {
			t.Fatal("the connector has", method)
		}
	}
	if !owned["task.owner.list"].Shared || !owned["task.owner.stop"].Concurrent {
		t.Fatal("an owner's call holds the pipe")
	}
}

// The answer is the example the desktop reads in its own test.
func TestOwnerListAnswersTheSharedExample(t *testing.T) {
	owned := &ownerScript{}
	owned.rows = []handoffsvc.OwnedRow{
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
	out := owner(t, owned, "task.owner.list", "", struct{}{})
	if out.Status != "ok" || json.Unmarshal(out.Data, &got) != nil || !reflect.DeepEqual(got, fixture["TaskHandoffOwnedList"]) {
		t.Fatal(out.Status, out.Code, string(out.Data))
	}
	owned.rows, owned.err = nil, task.ErrUnknown
	if out := owner(t, owned, "task.owner.list", "", struct{}{}); out.Status != "unknown" || len(out.Data) != 0 {
		t.Fatal(out)
	}
}

func TestOwnerStopCarriesItsNamesAndTellsItsReceipt(t *testing.T) {
	owned := &ownerScript{}
	owned.stopped = handoffsvc.StopResult{TaskID: "t-000000000000000000000001", Requested: true, Receipt: task.Receipt{State: task.Uncertain}}
	asked := press()
	out := owner(t, owned, "task.owner.stop", "press", asked)
	if out.Status != "unknown" || len(out.Data) == 0 ||
		!slices.Equal(owned.stops, []handoffsvc.OwnerStop{{OperationID: "press", TaskID: "t-000000000000000000000001", DispatchID: "dispatch-1", DeadlineMillis: asked.DeadlineMillis}}) {
		t.Fatal(out.Status, out.Code, owned.stops)
	}
	for _, c := range []struct {
		err          error
		status, code string
	}{
		{task.ErrUnavailable, "unavailable", "TASK_UNAVAILABLE"},
		{task.ErrNotFound, "refused", "TASK_NOT_FOUND"},
		{errors.Join(task.ErrUnknown, task.ErrNotFound), "unknown", "TASK_OUTCOME_UNKNOWN"},
	} {
		owned.err = c.err
		if out := owner(t, owned, "task.owner.stop", "press", press()); out.Status != c.status || out.Code != c.code || len(out.Data) != 0 {
			t.Fatal(c.err, out.Status, out.Code)
		}
	}
}

func TestOwnerCallsThatDoNotReadReachNothing(t *testing.T) {
	owned := &ownerScript{}
	for name, out := range map[string]*envelope.Outcome{
		"a list with an operation": owner(t, owned, "task.owner.list", "operation", struct{}{}),
		"a stop without one":       owner(t, owned, "task.owner.stop", "", press()),
		"a stop of nothing":        owner(t, owned, "task.owner.stop", "press", struct{}{}),
	} {
		if out.Status != "refused" || out.Code != "invalid_ingress_request" || len(owned.stops) != 0 {
			t.Fatal(name, out.Status, out.Code)
		}
	}
}
