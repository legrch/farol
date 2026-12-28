package handoff

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/envelope"
)

const head = "0123456789012345678901234567890123456789"

func deadlines() *budget.Capability { return budget.New(time.Now, context.WithDeadline) }

func call(t *testing.T, methods map[string]envelope.Method, name, operation string, body, into any) *envelope.Outcome {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := methods[name].Handle(context.Background(), envelope.Request{RequestID: "request", OperationID: operation, Body: raw})
	if err != nil {
		t.Fatal(name, err)
	}
	if into != nil {
		if out.Status != "ok" {
			t.Fatal(name, out.Status, out.Code)
		}
		if err := json.Unmarshal(out.Data, into); err != nil {
			t.Fatal(name, err)
		}
	}
	return out
}

func deadline() string { return fmt.Sprint(time.Now().Add(15 * time.Second).UnixMilli()) }

var reads = []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.operation", "task.handoff.result", "task.handoff.status"}

// scripted answers each operation with what the test put there, after during.
type scripted struct {
	during  func(context.Context)
	err     error
	called  int
	message string
	// evidence says whether the last status asked for it.
	evidence bool
	// receipt is that of a change; zero is one Codex took.
	receipt task.Receipt
}

func (s *scripted) ask(ctx context.Context) error {
	s.called++
	if s.during != nil {
		s.during(ctx)
	}
	return s.err
}
func (s *scripted) Catalogue(ctx context.Context, _ handoffsvc.CatalogueQuery) (*handoffsvc.CatalogueResult, error) {
	return &handoffsvc.CatalogueResult{}, s.ask(ctx)
}
func (s *scripted) List(ctx context.Context, _ handoffsvc.ListQuery) (*handoffsvc.ListResult, error) {
	return &handoffsvc.ListResult{}, s.ask(ctx)
}
func (s *scripted) Status(ctx context.Context, q handoffsvc.StatusQuery) (*handoffsvc.StatusResult, error) {
	s.evidence = q.IncludeEvidence
	return &handoffsvc.StatusResult{}, s.ask(ctx)
}
func (s *scripted) Result(ctx context.Context, _ handoffsvc.ResultQuery) (*handoffsvc.ResultResult, error) {
	return &handoffsvc.ResultResult{}, s.ask(ctx)
}
func (s *scripted) Operation(ctx context.Context, _ handoffsvc.OperationQuery) (*handoffsvc.OperationResult, error) {
	return &handoffsvc.OperationResult{}, s.ask(ctx)
}
func (s *scripted) told() task.Receipt {
	receipt := s.receipt
	if receipt.State == "" {
		receipt.State = task.Known
	}
	return receipt
}
func (s *scripted) Create(ctx context.Context, c handoffsvc.CreateCommand) (*handoffsvc.CreateResult, error) {
	s.message = c.Message
	return &handoffsvc.CreateResult{TaskID: "t-0123456789abcdef01234567", Accepted: true, Receipt: s.told()}, s.ask(ctx)
}
func (s *scripted) Message(ctx context.Context, c handoffsvc.MessageCommand) (*handoffsvc.MessageResult, error) {
	s.message = strings.Join([]string{"message", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &handoffsvc.MessageResult{TaskID: c.TaskID, DispatchID: c.DispatchID, Accepted: true, Receipt: s.told()}, s.ask(ctx)
}
func (s *scripted) Continue(ctx context.Context, c handoffsvc.ContinueCommand) (*handoffsvc.ContinueResult, error) {
	s.message = strings.Join([]string{"continue", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &handoffsvc.ContinueResult{TaskID: c.TaskID, DispatchID: c.OperationID, Accepted: true, Receipt: s.told()}, s.ask(ctx)
}
func (s *scripted) Stop(ctx context.Context, c handoffsvc.StopCommand) (*handoffsvc.StopResult, error) {
	s.message = strings.Join([]string{"stop", c.OperationID, c.TaskID, c.DispatchID}, " ")
	return &handoffsvc.StopResult{TaskID: c.TaskID, Requested: true, Receipt: s.told()}, s.ask(ctx)
}

// methods are all nine over tasks.
func methods(tasks Tasks) map[string]envelope.Method {
	all := Reads(tasks)
	maps.Copy(all, Changes(tasks))
	return all
}

func creation() map[string]string {
	return map[string]string{"deadlineMillis": deadline(), "projectId": "project", "expectedRevision": head, "message": "do the work"}
}

// change is the body of one change of a task, and the operations that make one.
func change(name string) map[string]string {
	body := map[string]string{"deadlineMillis": deadline(), "taskId": "t-0123456789abcdef01234567", "dispatchId": "dispatch"}
	switch name {
	case "task.handoff.create":
		return creation()
	case "task.handoff.message", "task.handoff.continue":
		body["message"] = "go on"
	}
	return body
}

var changes = []string{"task.handoff.continue", "task.handoff.create", "task.handoff.message", "task.handoff.stop"}

func said(t *testing.T, out *envelope.Outcome, status, code string) {
	t.Helper()
	if out.Status != status || out.Code != code || status != "ok" && out.Data != nil {
		t.Fatal(out.Status, out.Code, string(out.Data))
	}
}

func TestReadsAndChangesAreTwoSets(t *testing.T) {
	tasks := &scripted{}
	if got := slices.Sorted(maps.Keys(Reads(tasks))); !slices.Equal(got, reads) {
		t.Fatal(got)
	}
	if got := slices.Sorted(maps.Keys(Changes(tasks))); !slices.Equal(got, changes) {
		t.Fatal(got)
	}
	for name, method := range methods(tasks) {
		if method.Shared == slices.Contains(changes, name) || method.Concurrent || !method.Settles {
			t.Fatal(name, "runs beside other calls", method.Shared, method.Concurrent, method.Settles)
		}
	}
}

func TestEveryReadIsAnsweredThroughItsShape(t *testing.T) {
	tasks := &scripted{}
	methods := methods(tasks)
	for name, body := range map[string]any{
		"task.handoff.catalogue": struct{}{},
		"task.handoff.list":      map[string]any{"limit": 5, "cursor": "t-0123456789abcdef01234567"},
	} {
		said(t, call(t, methods, name, "", body, nil), "ok", "")
	}
	// A value the wire cannot name is not answered.
	for name, body := range map[string]any{
		"task.handoff.status":    map[string]string{"taskId": "t-0123456789abcdef01234567"},
		"task.handoff.result":    map[string]string{"taskId": "t-0123456789abcdef01234567", "dispatchId": "dispatch"},
		"task.handoff.operation": map[string]string{"operationId": "operation"},
	} {
		said(t, call(t, methods, name, "", body, nil), "unknown", "TASK_OUTCOME_UNKNOWN")
	}
	if tasks.called != 5 {
		t.Fatal("asked", tasks.called)
	}
}

func TestAStatusAsksForEvidenceOnlyWhenItsCallerDid(t *testing.T) {
	tasks := &scripted{}
	methods := methods(tasks)
	for _, asked := range []bool{true, false} {
		call(t, methods, "task.handoff.status", "", map[string]any{"taskId": "t-0123456789abcdef01234567", "includeEvidence": asked}, nil)
		if tasks.evidence != asked {
			t.Fatal("asked", asked, "passed", tasks.evidence)
		}
	}
}

func TestARequestThatDoesNotReadNeverReachesTheLifetime(t *testing.T) {
	tasks := &scripted{}
	methods := methods(tasks)
	said(t, call(t, methods, "task.handoff.list", "operation", struct{}{}, nil), "refused", "invalid_ingress_request")
	said(t, call(t, methods, "task.handoff.list", "", map[string]any{"limit": 51}, nil), "refused", "invalid_ingress_request")
	said(t, call(t, methods, "task.handoff.status", "", map[string]string{"taskId": "other"}, nil), "refused", "invalid_ingress_request")
	said(t, call(t, methods, "task.handoff.create", "", creation(), nil), "refused", "invalid_ingress_request")
	if tasks.called != 0 {
		t.Fatal("something ran", tasks.called)
	}
}

func TestAcceptedIsNotStarted(t *testing.T) {
	for name, c := range map[string]struct {
		receipt      task.Receipt
		status, code string
	}{
		"started":            {task.Receipt{State: task.Known}, "ok", ""},
		"not known":          {task.Receipt{State: task.Uncertain}, "unknown", "TASK_OUTCOME_UNKNOWN"},
		"refused":            {task.Receipt{State: task.Rejected, Code: "TASK_AUTHORITY_REFUSED"}, "refused", "TASK_AUTHORITY_REFUSED"},
		"refused and silent": {task.Receipt{State: task.Rejected}, "refused", "TASK_STATE_REFUSED"},
	} {
		tasks := &scripted{}
		tasks.receipt = c.receipt
		out := call(t, methods(tasks), "task.handoff.create", "operation", creation(), nil)
		var made struct {
			Accepted bool `json:"accepted"`
		}
		if out.Status != c.status || out.Code != c.code || json.Unmarshal(out.Data, &made) != nil || !made.Accepted {
			t.Fatal(name, out.Status, out.Code, string(out.Data))
		}
	}
}

func TestEveryChangeCarriesItsNamesAndTheCertaintyOfItsReceipt(t *testing.T) {
	for name, told := range map[string]string{
		"task.handoff.message":  "message operation t-0123456789abcdef01234567 dispatch go on",
		"task.handoff.continue": "continue operation t-0123456789abcdef01234567 dispatch go on",
		"task.handoff.stop":     "stop operation t-0123456789abcdef01234567 dispatch",
	} {
		for how, c := range map[string]struct {
			receipt      task.Receipt
			status, code string
		}{
			"taken":       {task.Receipt{State: task.Known}, "ok", ""},
			"not known":   {task.Receipt{State: task.Uncertain}, "unknown", "TASK_OUTCOME_UNKNOWN"},
			"never known": {task.Receipt{State: task.Uncertain, Code: task.NeverKnown}, "unknown", "TASK_OUTCOME_NEVER_KNOWN"},
			"not sent":    {task.Receipt{State: task.Rejected, Code: task.NotSent}, "refused", "TASK_NOT_SENT"},
		} {
			tasks := &scripted{}
			tasks.receipt = c.receipt
			out := call(t, methods(tasks), name, "operation", change(name), nil)
			if out.Status != c.status || out.Code != c.code || len(out.Data) == 0 || tasks.message != told {
				t.Fatal(name, how, out.Status, out.Code, string(out.Data), tasks.message)
			}
		}
		// A change with nothing to name its turn is not a request.
		tasks := &scripted{}
		body := change(name)
		delete(body, "dispatchId")
		said(t, call(t, methods(tasks), name, "operation", body, nil), "refused", "invalid_ingress_request")
		said(t, call(t, methods(tasks), name, "", change(name), nil), "refused", "invalid_ingress_request")
		if tasks.called != 0 {
			t.Fatal(name, "something ran")
		}
	}
}

// The end of the connector ends what a call may still execute, and not the call.
func TestTheEndOfAConnectorReachesTheOperation(t *testing.T) {
	for name, method := range map[string]string{"a read": "task.handoff.catalogue", "a change": "task.handoff.stop"} {
		tasks, over := &scripted{}, make(chan struct{})
		tasks.during = func(ctx context.Context) {
			execution, cancel := deadlines().Execution(ctx)
			defer cancel()
			if execution.Err() != nil {
				t.Error(name, "ended before its connector")
			}
			close(over)
			select {
			case <-execution.Done():
			case <-time.After(5 * time.Second):
				t.Error(name, "outlived its connector")
			}
			if ctx.Err() != nil {
				t.Error(name, "cannot be settled")
			}
		}
		operation, body := "", any(struct{}{})
		if method == "task.handoff.stop" {
			operation, body = "operation", change(method)
		}
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		out, err := methods(tasks)[method].Handle(context.Background(), envelope.Request{OperationID: operation, Body: raw, Ending: over})
		if err != nil || out.Status != "ok" || tasks.called != 1 {
			t.Fatal(name, out, err)
		}
	}
}
