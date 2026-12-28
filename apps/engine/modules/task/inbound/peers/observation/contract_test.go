package observation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/observation"
)

// Scripted storage port: only Read is reachable before the contract refuses.
type emptyJournal struct{ repo.TurnJournal }

func (emptyJournal) Read(context.Context, string) (*repo.Snapshot, error) { return nil, nil }

type noAuthority struct{ peer.Authority }

func service(t *testing.T) *tasksvc.Service {
	t.Helper()
	s, err := tasksvc.New(emptyJournal{}, noAuthority{}, nil, nil, func(task.Intent, string, string) string { return "digest" }, func(func(context.Context, task.Reference) error) client.Progress { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func code(t *testing.T, err error) string {
	t.Helper()
	var failure *observation.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("expected a classified failure, got %v", err)
	}
	return failure.Code
}

func TestNewRefusesMissingService(t *testing.T) {
	if _, err := observation.New(nil); code(t, err) != "TASK_UNAVAILABLE" {
		t.Fatal(err)
	}
}

func TestReadClassifiesServiceRefusalsWithoutLeakingDetail(t *testing.T) {
	contract, err := observation.New(service(t))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		req  observation.Request
		code string
	}{
		"malformed identifiers": {observation.Request{Limit: 1}, "TASK_INPUT_INVALID"},
		"limit out of range":    {observation.Request{TaskID: "task-1", DispatchID: "dispatch-1", Limit: 0}, "TASK_INPUT_INVALID"},
		"absent task":           {observation.Request{TaskID: "task-1", DispatchID: "dispatch-1", Limit: 1}, "TASK_NOT_FOUND"},
	}
	for name, tc := range cases {
		if out, err := contract.Read(context.Background(), tc.req); out != nil || code(t, err) != tc.code {
			t.Fatalf("%s: %+v %v", name, out, err)
		}
	}
}

func TestReadOnZeroContractIsUnavailable(t *testing.T) {
	var contract *observation.Contract
	if _, err := contract.Read(context.Background(), observation.Request{}); code(t, err) != "TASK_UNAVAILABLE" {
		t.Fatal(err)
	}
}

func TestNewRefusesTypedNilService(t *testing.T) {
	var missing *tasksvc.Service
	out, err := observation.New(missing)
	if out != nil || code(t, err) != "TASK_UNAVAILABLE" {
		t.Fatal(out, err)
	}
}

type held struct{ result *tasksvc.ExecutionResult }

func (h held) Execution(context.Context, tasksvc.ExecutionQuery) (*tasksvc.ExecutionResult, error) {
	return h.result, nil
}

func TestChangedResponsesDoNotReachWhatTheServiceHolds(t *testing.T) {
	owned := held{&tasksvc.ExecutionResult{Page: task.EventPage{Events: []task.ExecutionEvent{{EventID: "event"}}}}}
	contract, err := observation.New(owned)
	if err != nil {
		t.Fatal(err)
	}
	out, err := contract.Read(context.Background(), observation.Request{})
	if err != nil || len(out.Events) != 1 {
		t.Fatal(out, err)
	}
	out.Events[0].EventID = "changed"
	if owned.result.Page.Events[0].EventID != "event" {
		t.Fatal("caller changed the held page")
	}
}
