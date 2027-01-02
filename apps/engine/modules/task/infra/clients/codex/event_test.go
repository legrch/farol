package codex

// The real producer, RPC parser, mapper and application run against an in-memory
// WebSocket peer and journal. No socket, executable, daemon or provider is used.

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/pkg/fields"
	"github.com/legrch/farol/tests/support/frame"
)

type eventJournal struct {
	repoport.AdmissionJournal // what no test here reaches
	mu                        sync.Mutex
	op                        *repoport.OperationRecord
	snapshot                  *repoport.Snapshot
	failEvent                 bool
}

func (j *eventJournal) IsFenced() bool     { return false }
func (j *eventJournal) IsUnreadable() bool { return false }

func (j *eventJournal) FindOperation(_ context.Context, id string) (*repoport.OperationRecord, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.op == nil || j.op.Intent.OperationID != id {
		return nil, nil
	}
	out := *j.op
	out.Events.Events = append([]task.ExecutionEvent(nil), out.Events.Events...)
	return &out, nil
}
func (j *eventJournal) FindTask(_ context.Context, id string) (*repoport.Snapshot, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.snapshot == nil || j.snapshot.Task.ID() != id {
		return nil, nil
	}
	out := *j.snapshot
	return &out, nil
}
func (j *eventJournal) AdmitTask(_ context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.op != nil {
		return nil, domain.ErrConflict
	}
	if p.Revision != 0 {
		return nil, domain.ErrConflict
	}
	j.op = &repoport.OperationRecord{
		Intent:  p.Intent,
		Receipt: task.Receipt{State: task.Uncertain},
	}
	j.snapshot = &repoport.Snapshot{
		Task:     p.Prepared,
		Pending:  p.Intent.OperationID,
		Revision: 1,
	}
	return &repoport.Admission{
		Operation: *j.op,
		Snapshot:  *j.snapshot,
		Claimed:   true,
	}, nil
}
func (j *eventJournal) RecordProgress(_ context.Context, p repoport.RecordProgressParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.op == nil || p.OperationID != j.snapshot.Pending || !j.op.Lineage.Extend(p.Lineage, task.Codex) {
		return domain.ErrIdentity
	}
	j.op.Lineage = p.Lineage
	return nil
}
func (j *eventJournal) FinishTask(_ context.Context, p repoport.FinishTaskParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.op == nil || p.OperationID != j.snapshot.Pending || j.op.Settled {
		return domain.ErrState
	}
	j.op.Settled = true
	j.op.Receipt = p.Receipt
	j.snapshot.Task = p.Task
	j.snapshot.Pending = ""
	j.snapshot.Revision++
	return nil
}
func (j *eventJournal) RecordObservation(_ context.Context, p repoport.RecordObservationParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if p.Snapshot.Revision != j.snapshot.Revision || j.snapshot.Pending != "" || p.Task.Reference() != j.snapshot.Task.Reference() {
		return domain.ErrState
	}
	j.snapshot.Task = p.Task
	j.snapshot.Revision++
	if p.Task.Lifecycle().Terminal() {
		j.op.Receipt.Lifecycle = p.Task.Lifecycle()
		j.op.Receipt.Result = p.Task.Result()
	}
	return nil
}
func (j *eventJournal) RecordEvent(_ context.Context, e task.ExecutionEvent) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.failEvent {
		return domain.ErrUnknown
	}
	if j.op == nil || e.Reference != j.op.Lineage || e.RunID != j.op.Intent.TaskID || e.DispatchID != j.op.Intent.OperationID {
		return domain.ErrIdentity
	}
	next, err := j.op.Events.Append(e, task.Codex)
	if err == nil {
		j.op.Events = next
	}
	return err
}

type eventAuthority struct {
	binding task.Binding
	denied  bool
}

func (a *eventAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}
func (a *eventAuthority) Recheck(_ context.Context, b task.Binding) error {
	if a.denied || b != a.binding {
		return domain.ErrIdentity
	}
	return nil
}
func eventService(t *testing.T, c *Client) (capabilityport.HandoffTurn, *eventJournal, *eventAuthority, capabilityport.HandoffEffect) {
	t.Helper()
	j := &eventJournal{}
	a := &eventAuthority{binding: c.selection.Binding}
	c.recheck = a.Recheck
	// The turn owns its admission, as every handed off one does.
	c.message = messageQualification(c.selection)
	owner, err := admissioncap.New(j, "task-exact", &taskrepo.Standing{})
	if err != nil {
		t.Fatal(err)
	}
	route, err := owner.Select(task.CurrentBinding{
		OwnerID:       "owner",
		SessionID:     "session",
		TaskID:        "task-exact",
		TaskEpoch:     1,
		ParticipantID: "participant",
		TurnID:        "farol-turn",
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := turns(t).Build(capabilityport.BuildParams{
		Route:     route,
		Over:      c,
		Authority: a,
		Effects:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	b := a.binding
	req := capabilityport.HandoffEffect{
		Action:      task.Create,
		OperationID: "event-dispatch",
		TaskID:      "task-exact",
		Message:     "bounded fixture",
		Selection: task.Selection{
			Provider:    b.Provider,
			ProjectID:   b.ProjectID,
			WorkspaceID: b.WorkspaceID,
			ModelAlias:  b.ModelAlias,
			Effort:      b.Effort,
		},
	}
	return s, j, a, req
}
func sendEvent(conn net.Conn, method string, params map[string]any) error {
	raw, err := json.Marshal(map[string]any{
		"method": method,
		"params": params,
	})
	if err != nil {
		return err
	}
	return frame.Send(conn, 1, raw)
}
func turnParams(turn string, status string) map[string]any {
	return map[string]any{
		"threadId": "thread-exact",
		"turn":     map[string]any{"id": turn, "status": status},
	}
}
func itemParams(id, kind string) map[string]any {
	return map[string]any{
		"threadId": "thread-exact",
		"turnId":   "turn-exact",
		"item": map[string]any{
			"id":       id,
			"type":     kind,
			"status":   "completed",
			"exitCode": 0,
			"command":  "PRIVATE_COMMAND",
			"text":     strings.Repeat("PRIVATE_BODY", 7000),
			"output":   "PRIVATE_OUTPUT",
		},
	}
}

// The code of a failed command reaches the journal, and the -1 of one that could
// not start is no code and does not end the connection.
func TestObservedFailedCommandsKeepTheirCodeAndTheConnection(t *testing.T) {
	c, f := newFixture(t)
	s, j, _, req := eventService(t, c)
	failed := func(id string, code int) map[string]any {
		params := itemParams(id, "commandExecution")
		item := params["item"].(map[string]any)
		item["status"], item["exitCode"] = "failed", code
		return params
	}
	f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
		if q.method != "turn/start" {
			return nil
		}
		for _, params := range []map[string]any{failed("unstarted", -1), failed("false", 1)} {
			if err := sendEvent(conn, "item/completed", params); err != nil {
				return err
			}
		}
		return nil
	}
	created, err := s.Apply(context.Background(), req)
	if err != nil || created.State != task.Known {
		t.Fatal(created, err)
	}
	op, _ := j.FindOperation(context.Background(), req.OperationID)
	events := op.Events.Events
	if len(events) != 2 || events[0].HasExitCode || events[0].Source != task.RuntimeEvidence || !events[1].HasExitCode || events[1].ExitCode != 1 || events[1].Source != task.ToolReceiptEvidence {
		t.Fatal(events)
	}
}

// The grant is checked under eventMu, which a control of the turn waits for: a
// check that hangs ends with the call budget and counts as no grant, whichever
// of the checks of one event it is.
func TestAHungGrantCheckOfAnEventEndsWithTheCallBudget(t *testing.T) {
	for name, tc := range map[string]struct {
		hangs    int
		recorded int
	}{
		"before the event is read":   {hangs: 1},
		"before it is recorded":      {hangs: 2},
		"after it has been recorded": {hangs: 3, recorded: 1},
	} {
		for answer, late := range map[string]error{
			"refused":          domain.ErrIdentity,
			"granted too late": nil,
		} {
			t.Run(name+"/"+answer, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					c, _ := newFixture(t)
					asked, recorded := 0, 0
					c.recheck = func(ctx context.Context, _ task.Binding) error {
						if asked++; asked != tc.hangs {
							return nil
						}
						<-ctx.Done()
						return late
					}
					c.connection = &proxy{}
					defer func() { c.connection = nil }()
					c.events = &eventRoute{
						dispatch:   dispatch(c.selection, "hung-check"),
						ref:        completeRef(),
						stream:     "stream-exact",
						generation: 1,
						record:     func(ctx context.Context, _ task.ExecutionEvent) error { recorded++; return ctx.Err() },
					}
					raw, err := json.Marshal(map[string]any{
						"method": "turn/started",
						"params": turnParams("turn-exact", "inProgress"),
					})
					if err != nil {
						t.Fatal(err)
					}
					event, err := fields.Parse(raw)
					if err != nil {
						t.Fatal(err)
					}
					started, done := time.Now(), make(chan error, 1)
					go func() { done <- c.notification(event) }()
					synctest.Wait()
					if c.eventMu.TryLock() {
						c.eventMu.Unlock()
						t.Fatal("the check does not hang under the lock")
					}
					select {
					case err := <-done:
						if err == nil || time.Since(started) != callBudget {
							t.Fatal(err, time.Since(started))
						}
					case <-time.After(2 * callBudget):
						c.cancel()
						t.Fatal("a control would wait past its budget", <-done)
					}
					if asked != tc.hangs || recorded != tc.recorded {
						t.Fatal("asked", asked, "recorded", recorded)
					}
				})
			})
		}
	}
}
