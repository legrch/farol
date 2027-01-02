package handoff

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

const head = "0123456789012345678901234567890123456789"

func deadlines() *budgetcap.Capability { return budgetcap.New(time.Now, systemclock.System{}) }

func call(t *testing.T, methods map[string]envelope.Method, name, operation string, body, into any) *envelope.Outcome {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := methods[name].Handle(context.Background(), envelope.Request{
		RequestID:   "request",
		OperationID: operation,
		Body:        raw,
	})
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
	// What a read answers; nil is one that is empty.
	catalogued *handoffsvc.ReadCatalogueResult
	listed     *handoffsvc.ListHandoffsResult
	looked     *handoffsvc.ReadHandoffStatusResult
	ended      *handoffsvc.ReadHandoffResultResult
	recalled   *handoffsvc.ReadOperationResult
	asked      any
}

func (s *scripted) ask(ctx context.Context) error {
	s.called++
	if s.during != nil {
		s.during(ctx)
	}
	return s.err
}
func (s *scripted) ReadCatalogue(ctx context.Context) (*handoffsvc.ReadCatalogueResult, error) {
	s.asked = nil
	return cmp.Or(s.catalogued, &handoffsvc.ReadCatalogueResult{}), s.ask(ctx)
}
func (s *scripted) ListHandoffs(ctx context.Context, q handoffsvc.ListHandoffsQuery) (*handoffsvc.ListHandoffsResult, error) {
	s.asked = q
	return cmp.Or(s.listed, &handoffsvc.ListHandoffsResult{}), s.ask(ctx)
}
func (s *scripted) ReadHandoffStatus(ctx context.Context, q handoffsvc.ReadHandoffStatusCommand) (*handoffsvc.ReadHandoffStatusResult, error) {
	s.asked = q
	s.evidence = q.IncludeEvidence
	return cmp.Or(s.looked, &handoffsvc.ReadHandoffStatusResult{}), s.ask(ctx)
}
func (s *scripted) ReadHandoffResult(ctx context.Context, q handoffsvc.ReadHandoffResultCommand) (*handoffsvc.ReadHandoffResultResult, error) {
	s.asked = q
	return cmp.Or(s.ended, &handoffsvc.ReadHandoffResultResult{}), s.ask(ctx)
}
func (s *scripted) ReadOperation(ctx context.Context, q handoffsvc.ReadOperationQuery) (*handoffsvc.ReadOperationResult, error) {
	s.asked = q
	return cmp.Or(s.recalled, &handoffsvc.ReadOperationResult{}), s.ask(ctx)
}
func (s *scripted) told() task.Receipt {
	receipt := s.receipt
	if receipt.State == "" {
		receipt.State = task.Known
	}
	return receipt
}
func (s *scripted) CreateHandoff(ctx context.Context, c handoffsvc.CreateHandoffCommand) (*handoffsvc.CreateHandoffResult, error) {
	s.asked = c
	s.message = c.Message
	return &handoffsvc.CreateHandoffResult{
		TaskID:   "t-0123456789abcdef01234567",
		Accepted: true,
		Receipt:  s.told(),
	}, s.ask(ctx)
}
func (s *scripted) SendMessage(ctx context.Context, c handoffsvc.SendMessageCommand) (*handoffsvc.SendMessageResult, error) {
	s.asked = c
	s.message = strings.Join([]string{"message", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &handoffsvc.SendMessageResult{
		TaskID:     c.TaskID,
		DispatchID: c.DispatchID,
		Accepted:   true,
		Receipt:    s.told(),
	}, s.ask(ctx)
}
func (s *scripted) ContinueHandoff(ctx context.Context, c handoffsvc.ContinueHandoffCommand) (*handoffsvc.ContinueHandoffResult, error) {
	s.asked = c
	s.message = strings.Join([]string{"continue", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &handoffsvc.ContinueHandoffResult{
		TaskID:     c.TaskID,
		DispatchID: c.OperationID,
		Accepted:   true,
		Receipt:    s.told(),
	}, s.ask(ctx)
}
func (s *scripted) StopHandoff(ctx context.Context, c handoffsvc.StopHandoffCommand) (*handoffsvc.StopHandoffResult, error) {
	s.asked = c
	s.message = strings.Join([]string{"stop", c.OperationID, c.TaskID, c.DispatchID}, " ")
	return &handoffsvc.StopHandoffResult{
		TaskID:    c.TaskID,
		Requested: true,
		Receipt:   s.told(),
	}, s.ask(ctx)
}

// methods opens the server as boot does, with all nine.
func methods(tasks Tasks) map[string]envelope.Method {
	return granted(tasks, task.SelectedRights())
}

func granted(tasks Tasks, rights task.HandoffRights) map[string]envelope.Method {
	return served(New(tasks).Register, func(opened map[string]rpc.Method) map[string]envelope.Method {
		all := make(map[string]envelope.Method)
		for _, group := range Methods(opened, rights) {
			maps.Copy(all, group)
		}
		return all
	}, procedures...)
}

var procedures = []string{
	taskv1connect.HandoffServiceCatalogueProcedure, taskv1connect.HandoffServiceListProcedure, taskv1connect.HandoffServiceStatusProcedure,
	taskv1connect.HandoffServiceResultProcedure, taskv1connect.HandoffServiceOperationProcedure, taskv1connect.HandoffServiceCreateProcedure,
	taskv1connect.HandoffServiceMessageProcedure, taskv1connect.HandoffServiceContinueProcedure, taskv1connect.HandoffServiceStopProcedure,
}

// served are the methods of one opened server.
func served(register func(*connect.Server), shown func(map[string]rpc.Method) map[string]envelope.Method, procedures ...string) map[string]envelope.Method {
	server := connect.NewServer()
	register(server)
	opened, err := rpc.Bind(server, invocation.Name, procedures...)
	if err != nil {
		panic(err)
	}
	return shown(opened)
}

func creation() map[string]string {
	return map[string]string{
		"deadlineMillis":   deadline(),
		"projectId":        "project",
		"expectedRevision": head,
		"message":          "do the work",
	}
}

// change is the body of one change of a task, and the operations that make one.
func change(name string) map[string]string {
	body := map[string]string{
		"deadlineMillis": deadline(),
		"taskId":         "t-0123456789abcdef01234567",
		"dispatchId":     "dispatch",
	}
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

func TestMethodsForEveryGrant(t *testing.T) {
	tasks := &scripted{}
	create := []string{"task.handoff.create"}
	for _, tc := range []struct {
		rights task.HandoffRights
		want   []string
	}{
		{task.HandoffRights{}, nil},
		{task.HandoffRights{See: true}, reads},
		{task.HandoffRights{Create: true}, create},
		{task.HandoffRights{
			See:    true,
			Create: true,
		}, slices.Concat(reads, create)},
		{task.HandoffRights{Control: true}, changes},
		{task.HandoffRights{
			See:     true,
			Control: true,
		}, slices.Concat(reads, changes)},
		{task.HandoffRights{
			Create:  true,
			Control: true,
		}, changes},
		{task.SelectedRights(), slices.Concat(reads, changes)},
	} {
		got := granted(tasks, tc.rights)
		slices.Sort(tc.want)
		if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, tc.want) {
			t.Fatal(tc.rights, names, tc.want)
		}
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
		call(t, methods, "task.handoff.status", "", map[string]any{
			"taskId":          "t-0123456789abcdef01234567",
			"includeEvidence": asked,
		}, nil)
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

// The end of the connector ends what a call may still execute, and not the call.
func TestTheEndOfAConnectorReachesTheOperation(t *testing.T) {
	for name, method := range map[string]string{
		"a read":   "task.handoff.catalogue",
		"a change": "task.handoff.stop",
	} {
		tasks, over := &scripted{}, make(chan struct{})
		tasks.during = func(ctx context.Context) {
			window := deadlines().Execution(ctx)
			execution, cancel := window.Context, window.Cancel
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
		out, err := methods(tasks)[method].Handle(context.Background(), envelope.Request{
			OperationID: operation,
			Body:        raw,
			Ending:      over,
		})
		if err != nil || out.Status != "ok" || tasks.called != 1 {
			t.Fatal(name, out, err)
		}
	}
}

// A caller that left before the method began was answered by nobody: no operation
// was asked, and nothing was done.
func TestACallThatEndedFirstReachesNoOperation(t *testing.T) {
	left, cancel := context.WithCancel(context.Background())
	cancel()
	tasks, owned := &scripted{}, &ownerScript{}
	all := methods(tasks)
	maps.Copy(all, ownerMethods(owned))
	for name, body := range map[string]any{
		"task.handoff.catalogue": struct{}{},
		"task.handoff.list":      struct{}{},
		"task.handoff.status":    map[string]string{"taskId": id24},
		"task.handoff.result":    map[string]string{"taskId": id24, "dispatchId": "dispatch"},
		"task.handoff.operation": map[string]string{"operationId": "operation"},
		"task.handoff.create":    creation(),
		"task.handoff.message":   change("task.handoff.message"),
		"task.handoff.continue":  change("task.handoff.continue"),
		"task.handoff.stop":      change("task.handoff.stop"),
		"task.owner.list":        struct{}{},
		"task.owner.stop":        press(),
	} {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		operation := "operation"
		if slices.Contains(reads, name) || name == "task.owner.list" {
			operation = ""
		}
		out, err := all[name].Handle(left, envelope.Request{
			OperationID: operation,
			Body:        raw,
		})
		if err != nil {
			t.Fatal(name, err)
		}
		said(t, out, "unavailable", "TASK_UNAVAILABLE")
	}
	if tasks.called != 0 || owned.called != 0 {
		t.Fatal("asked", tasks.called, owned.called)
	}
}

// answers calls one method and compares the whole of its data.
func answers(t *testing.T, out *envelope.Outcome, status, want string) {
	t.Helper()
	if out.Status != status || string(out.Data) != want {
		t.Fatalf("%s %s\n%s\n%s", out.Status, out.Code, out.Data, want)
	}
}
