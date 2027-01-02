package handoff

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
)

// ownerScript answers the owner's operations with what the test put there.
type ownerScript struct {
	release task.Release
	rows    []ownersvc.Row
	stopped ownersvc.StopHandoffResult
	err     error
	stops   []ownersvc.StopHandoffCommand
	called  int
}

func (o *ownerScript) ListHandoffs(context.Context) (*ownersvc.ListHandoffsResult, error) {
	o.called++
	return &ownersvc.ListHandoffsResult{Rows: o.rows}, o.err
}

func (o *ownerScript) StopHandoff(_ context.Context, c ownersvc.StopHandoffCommand) (*ownersvc.StopHandoffResult, error) {
	o.called++
	o.stops = append(o.stops, c)
	if o.err != nil {
		return nil, o.err
	}
	return &o.stopped, nil
}

// ownerMethods opens the owner's server as boot does.
func ownerMethods(owned Owned) map[string]envelope.Method {
	return served(NewOwner(owned).Register, OwnerMethods, taskv1connect.OwnerServiceListProcedure, taskv1connect.OwnerServiceReleaseProcedure, taskv1connect.OwnerServiceStopProcedure)
}

func callOwner(t *testing.T, owned Owned, name, operation string, body any) *envelope.Outcome {
	t.Helper()
	return call(t, ownerMethods(owned), name, operation, body, nil)
}

func press() wire.TaskHandoffStop {
	return wire.TaskHandoffStop{
		TaskId:         "t-000000000000000000000001",
		DispatchId:     "dispatch-1",
		DeadlineMillis: deadline(),
	}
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
	owned := ownerMethods(&ownerScript{})
	if names := slices.Sorted(maps.Keys(owned)); !slices.Equal(names, []string{"task.owner.list", "task.owner.release", "task.owner.stop"}) {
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

func TestOwnerCallsThatDoNotReadReachNothing(t *testing.T) {
	owned := &ownerScript{}
	for name, out := range map[string]*envelope.Outcome{
		"a list with an operation": callOwner(t, owned, "task.owner.list", "operation", struct{}{}),
		"a stop without one":       callOwner(t, owned, "task.owner.stop", "", press()),
		"a stop of nothing":        callOwner(t, owned, "task.owner.stop", "press", struct{}{}),
	} {
		if out.Status != "refused" || out.Code != "invalid_ingress_request" || len(owned.stops) != 0 {
			t.Fatal(name, out.Status, out.Code)
		}
	}
}
