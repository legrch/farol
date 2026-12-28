package handoff

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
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
	during  func(capability.HandoffCaller)
	err     error
	called  int
	message string
	// evidence says whether the last status asked for it.
	evidence bool
	// receipt is that of a change; zero is one Codex took.
	receipt task.Receipt
}

func (s *scripted) ask(caller capability.HandoffCaller) error {
	s.called++
	if s.during != nil {
		s.during(caller)
	}
	return s.err
}
func (s *scripted) Catalogue(_ context.Context, q handoffsvc.CatalogueQuery) (*handoffsvc.CatalogueResult, error) {
	return &handoffsvc.CatalogueResult{}, s.ask(q.Caller)
}
func (s *scripted) List(_ context.Context, q handoffsvc.ListQuery) (*handoffsvc.ListResult, error) {
	return &handoffsvc.ListResult{}, s.ask(q.Caller)
}
func (s *scripted) Status(_ context.Context, q handoffsvc.StatusQuery) (*handoffsvc.StatusResult, error) {
	s.evidence = q.IncludeEvidence
	return &handoffsvc.StatusResult{}, s.ask(q.Caller)
}
func (s *scripted) Result(_ context.Context, q handoffsvc.ResultQuery) (*handoffsvc.ResultResult, error) {
	return &handoffsvc.ResultResult{}, s.ask(q.Caller)
}
func (s *scripted) Operation(_ context.Context, q handoffsvc.OperationQuery) (*handoffsvc.OperationResult, error) {
	return &handoffsvc.OperationResult{}, s.ask(q.Caller)
}
func (s *scripted) told() task.Receipt {
	receipt := s.receipt
	if receipt.State == "" {
		receipt.State = task.Known
	}
	return receipt
}
func (s *scripted) Create(_ context.Context, c handoffsvc.CreateCommand) (*handoffsvc.CreateResult, error) {
	s.message = c.Message
	return &handoffsvc.CreateResult{TaskID: "t-0123456789abcdef01234567", Accepted: true, Receipt: s.told()}, s.ask(c.Caller)
}
func (s *scripted) Message(_ context.Context, c handoffsvc.MessageCommand) (*handoffsvc.MessageResult, error) {
	s.message = strings.Join([]string{"message", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &handoffsvc.MessageResult{TaskID: c.TaskID, DispatchID: c.DispatchID, Accepted: true, Receipt: s.told()}, s.ask(c.Caller)
}
func (s *scripted) Continue(_ context.Context, c handoffsvc.ContinueCommand) (*handoffsvc.ContinueResult, error) {
	s.message = strings.Join([]string{"continue", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &handoffsvc.ContinueResult{TaskID: c.TaskID, DispatchID: c.OperationID, Accepted: true, Receipt: s.told()}, s.ask(c.Caller)
}
func (s *scripted) Stop(_ context.Context, c handoffsvc.StopCommand) (*handoffsvc.StopResult, error) {
	s.message = strings.Join([]string{"stop", c.OperationID, c.TaskID, c.DispatchID}, " ")
	return &handoffsvc.StopResult{TaskID: c.TaskID, Requested: true, Receipt: s.told()}, s.ask(c.Caller)
}

type granting struct {
	sandbox string
	err     error
	asked   int
}

func (g *granting) Current(context.Context) (*capability.HandoffGrant, error) {
	g.asked++
	if g.err != nil {
		return nil, g.err
	}
	return &capability.HandoffGrant{Sandbox: g.sandbox}, nil
}

// connector is one slot whose lease and publication a test withdraws.
type connector struct {
	refused, withdrawn, expired atomic.Bool
	kinds                       []string
}

func (c *connector) lease(kind string) func(context.Context) (time.Time, func(context.Context) error, error) {
	return func(context.Context) (time.Time, func(context.Context) error, error) {
		c.kinds = append(c.kinds, kind)
		if c.refused.Load() {
			return time.Time{}, nil, task.ErrState
		}
		return time.Now().Add(20 * time.Second), func(context.Context) error {
			if c.expired.Load() {
				return task.ErrState
			}
			return nil
		}, nil
	}
}

func (c *connector) slot() Slot {
	return Slot{Read: c.lease("read"), Write: c.lease("write"), Published: func(context.Context) error {
		if c.withdrawn.Load() {
			return task.ErrState
		}
		return nil
	}}
}

type run struct {
	tasks   *scripted
	grants  *granting
	slot    *connector
	opened  int
	retired atomic.Int32
	ingress *Ingress
}

func composed(rights Rights) *run {
	r := &run{tasks: &scripted{}, grants: &granting{sandbox: "workspace-write"}, slot: &connector{}}
	r.ingress = New(Config{Rights: rights, Grants: r.grants, Budget: deadlines(),
		Open: unopened,
		Retire: func(ctx context.Context, join func(context.Context) bool) error {
			r.retired.Add(1)
			join(ctx)
			return nil
		}})
	if r.ingress != nil {
		r.ingress.tasks = sync.OnceValues(func() (Tasks, error) { r.opened++; return r.tasks, nil })
	}
	return r
}

// unopened opens a lifetime without ports, over which nothing is served.
func unopened() (handoffsvc.Dependencies, error) { return handoffsvc.Dependencies{}, nil }

func (r *run) methods() map[string]envelope.Method { return r.ingress.Methods(nil, r.slot.slot()) }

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

func TestNothingIsServedWithoutTheRightToSee(t *testing.T) {
	base := map[string]envelope.Method{"task.codex.selected.read": {}}
	for name, rights := range map[string]Rights{"off": {}, "control alone": {Control: true}} {
		r := composed(rights)
		if r.ingress != nil {
			t.Fatal(name, "composed")
		}
		methods := r.ingress.Methods(base, r.slot.slot())
		if len(methods) != 1 {
			t.Fatal(name, slices.Collect(maps.Keys(methods)))
		}
		if err := r.ingress.Retire(context.Background()); err != nil || r.retired.Load() != 0 || r.opened != 0 {
			t.Fatal(name, "something ran", err)
		}
	}
	full := Config{Rights: Rights{See: true}, Grants: &granting{}, Budget: deadlines(), Open: unopened,
		Retire: func(context.Context, func(context.Context) bool) error { return nil }}
	for name, without := range map[string]func(*Config){
		"grants": func(c *Config) { c.Grants = nil }, "opening": func(c *Config) { c.Open = nil },
		"budget": func(c *Config) { c.Budget = nil }, "retire": func(c *Config) { c.Retire = nil },
	} {
		c := full
		without(&c)
		if New(c) != nil {
			t.Fatal("composed without", name)
		}
	}
}

func TestSightGivesOnlyReadsAndControlAddsTheChanges(t *testing.T) {
	base := map[string]envelope.Method{"task.codex.selected.read": {}}
	named := func(r *run) []string { return slices.Sorted(maps.Keys(r.ingress.Methods(base, r.slot.slot()))) }
	seen := composed(Rights{See: true})
	if got := named(seen); !slices.Equal(got, append([]string{"task.codex.selected.read"}, reads...)) {
		t.Fatal(got)
	}
	controlled := composed(Rights{See: true, Control: true})
	want := slices.Sorted(slices.Values(slices.Concat([]string{"task.codex.selected.read"}, changes, reads)))
	if got := named(controlled); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if len(base) != 1 || seen.opened != 0 || controlled.opened != 0 {
		t.Fatal("registration changed the base or opened the lifetime")
	}
	for name, method := range controlled.methods() {
		if method.Shared == slices.Contains(changes, name) || method.Concurrent {
			t.Fatal(name, "runs beside other calls", method.Shared, method.Concurrent)
		}
	}
	for name, slot := range map[string]Slot{"no read": {}, "no write": {Read: seen.slot.lease("read")}, "no publication": {Read: seen.slot.lease("read"), Write: seen.slot.lease("write")}} {
		if got := seen.ingress.Methods(base, slot); len(got) != 1 {
			t.Fatal(name, "served", len(got))
		}
	}
}

func TestEveryReadIsAnsweredThroughItsShape(t *testing.T) {
	r := composed(Rights{See: true})
	methods := r.methods()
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
	if r.opened != 1 || r.tasks.called != 5 {
		t.Fatal("the lifetime opened", r.opened, r.tasks.called)
	}
}

func TestAStatusAsksForEvidenceOnlyWhenItsCallerDid(t *testing.T) {
	r := composed(Rights{See: true})
	methods := r.methods()
	for _, asked := range []bool{true, false} {
		call(t, methods, "task.handoff.status", "", map[string]any{"taskId": "t-0123456789abcdef01234567", "includeEvidence": asked}, nil)
		if r.tasks.evidence != asked {
			t.Fatal("asked", asked, "passed", r.tasks.evidence)
		}
	}
}

func TestARequestThatDoesNotReadNeverReachesTheLifetime(t *testing.T) {
	r := composed(Rights{See: true, Control: true})
	methods := r.methods()
	said(t, call(t, methods, "task.handoff.list", "operation", struct{}{}, nil), "refused", "invalid_ingress_request")
	said(t, call(t, methods, "task.handoff.list", "", map[string]any{"limit": 51}, nil), "refused", "invalid_ingress_request")
	said(t, call(t, methods, "task.handoff.status", "", map[string]string{"taskId": "other"}, nil), "refused", "invalid_ingress_request")
	said(t, call(t, methods, "task.handoff.create", "", creation(), nil), "refused", "invalid_ingress_request")
	for name, millis := range map[string]string{"passed": "1", "too far": "99999999999999"} {
		body := creation()
		body["deadlineMillis"] = millis
		out := call(t, methods, "task.handoff.create", "operation", body, nil)
		if out.Status != "refused" || out.Code != "TASK_INPUT_INVALID" {
			t.Fatal(name, out.Status, out.Code)
		}
	}
	if r.opened != 0 || r.tasks.called != 0 || len(r.slot.kinds) != 0 {
		t.Fatal("something ran", r.opened, r.tasks.called, r.slot.kinds)
	}
}

func TestACallNeedsItsLeaseAndItsPublication(t *testing.T) {
	for name, withdraw := range map[string]func(*connector){
		"lease refused": func(c *connector) { c.refused.Store(true) },
		"lease ended":   func(c *connector) { c.expired.Store(true) },
		"withdrawn":     func(c *connector) { c.withdrawn.Store(true) },
	} {
		r := composed(Rights{See: true, Control: true})
		withdraw(r.slot)
		methods := r.methods()
		said(t, call(t, methods, "task.handoff.list", "", struct{}{}, nil), "unavailable", "TASK_UNAVAILABLE")
		said(t, call(t, methods, "task.handoff.create", "operation", creation(), nil), "unavailable", "TASK_UNAVAILABLE")
		if r.opened != 0 || r.tasks.called != 0 {
			t.Fatal(name, "reached the lifetime", r.opened, r.tasks.called)
		}
	}
}

// Reading the grant may make the scratch folder, so a change asks first whether
// its publication still names a task.
func TestAChangeAsksThePublicationBeforeItReadsTheGrant(t *testing.T) {
	r := composed(Rights{See: true, Control: true})
	r.slot.withdrawn.Store(true)
	said(t, call(t, r.methods(), "task.handoff.create", "operation", creation(), nil), "unavailable", "TASK_UNAVAILABLE")
	if r.grants.asked != 0 || len(r.slot.kinds) != 0 || r.opened != 0 {
		t.Fatal("a withdrawn publication was followed by", r.grants.asked, r.slot.kinds, r.opened)
	}
}

func TestWithdrawalDuringACallWithholdsTheAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		err          error
		status, code string
		effect       bool
	}{
		"a read":              {nil, "unavailable", "TASK_UNAVAILABLE", false},
		"a refused read":      {task.ErrNotFound, "unavailable", "TASK_UNAVAILABLE", false},
		"a read gone unknown": {task.ErrUnknown, "unknown", "TASK_OUTCOME_UNKNOWN", false},
		"a stored create":     {nil, "unknown", "TASK_OUTCOME_UNKNOWN", true},
		"an unknown create":   {task.ErrUnknown, "unknown", "TASK_OUTCOME_UNKNOWN", true},
		// A repeat of a stored create can be answered with a refusal.
		"a refused create":       {task.ErrIdentity, "unknown", "TASK_OUTCOME_UNKNOWN", true},
		"a create held by other": {capability.ErrHandoffHeld, "unknown", "TASK_OPERATION_IN_PROGRESS", true},
	} {
		for how, withdraw := range map[string]func(*connector){
			"lease": func(s *connector) { s.expired.Store(true) }, "publication": func(s *connector) { s.withdrawn.Store(true) },
		} {
			r := composed(Rights{See: true, Control: true})
			r.tasks.err = c.err
			r.tasks.during = func(caller capability.HandoffCaller) {
				if err := caller(context.Background()); err != nil {
					t.Fatal(name, how, "refused before the change", err)
				}
				withdraw(r.slot)
				if err := caller(context.Background()); err != task.ErrUnavailable {
					t.Fatal(name, how, "the service was not told", err)
				}
			}
			method, operation, body := "task.handoff.catalogue", "", any(struct{}{})
			if c.effect {
				method, operation, body = "task.handoff.create", "operation", creation()
			}
			out := call(t, r.methods(), method, operation, body, nil)
			if out.Status != c.status || out.Code != c.code || out.Data != nil {
				t.Fatal(name, how, out.Status, out.Code, string(out.Data))
			}
		}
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
		r := composed(Rights{See: true, Control: true})
		r.tasks.receipt = c.receipt
		out := call(t, r.methods(), "task.handoff.create", "operation", creation(), nil)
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
			r := composed(Rights{See: true, Control: true})
			r.tasks.receipt = c.receipt
			out := call(t, r.methods(), name, "operation", change(name), nil)
			if out.Status != c.status || out.Code != c.code || len(out.Data) == 0 || r.tasks.message != told {
				t.Fatal(name, how, out.Status, out.Code, string(out.Data), r.tasks.message)
			}
		}
		// A change with nothing to name its turn is not a request.
		r := composed(Rights{See: true, Control: true})
		body := change(name)
		delete(body, "dispatchId")
		said(t, call(t, r.methods(), name, "operation", body, nil), "refused", "invalid_ingress_request")
		said(t, call(t, r.methods(), name, "", change(name), nil), "refused", "invalid_ingress_request")
		if r.opened != 0 {
			t.Fatal(name, "something ran")
		}
	}
}

func TestAChangeTakesAWriteLeaseUnlessTheRouteOnlyReads(t *testing.T) {
	for name, c := range map[string]struct {
		grants granting
		kind   string
	}{
		"writes":    {granting{sandbox: "workspace-write"}, "write"},
		"reads":     {granting{sandbox: "read-only"}, "read"},
		"not known": {granting{err: errors.New("unread")}, "write"},
	} {
		r := composed(Rights{See: true, Control: true})
		*r.grants = c.grants
		methods := r.methods()
		var made struct {
			Accepted bool `json:"accepted"`
		}
		call(t, methods, "task.handoff.create", "operation", creation(), &made)
		call(t, methods, "task.handoff.catalogue", "", struct{}{}, nil)
		if !made.Accepted || r.tasks.message != "do the work" || !slices.Equal(r.slot.kinds, []string{c.kind, "read"}) {
			t.Fatal(name, made, r.slot.kinds)
		}
	}
}

// asking is a lifetime whose create, message and status wait for a Codex that does
// not answer.
type asking struct {
	*scripted
	began chan struct{}
}

func (a asking) Create(ctx context.Context, c handoffsvc.CreateCommand) (*handoffsvc.CreateResult, error) {
	execution, cancel := deadlines().Execution(ctx)
	defer cancel()
	close(a.began)
	<-execution.Done()
	if ctx.Err() != nil {
		return nil, task.ErrUnavailable // Nothing could be settled any more.
	}
	return &handoffsvc.CreateResult{TaskID: "t-0123456789abcdef01234567", Accepted: true, Receipt: task.Receipt{State: task.Uncertain}}, nil
}

// Message is one whose intent was not stored yet.
func (a asking) Message(ctx context.Context, _ handoffsvc.MessageCommand) (*handoffsvc.MessageResult, error) {
	execution, cancel := deadlines().Execution(ctx)
	defer cancel()
	close(a.began)
	<-execution.Done()
	return nil, task.ErrUnavailable
}

func (a asking) Status(ctx context.Context, _ handoffsvc.StatusQuery) (*handoffsvc.StatusResult, error) {
	close(a.began)
	<-ctx.Done()
	return nil, task.ErrUnavailable
}

// An owner's Stop ends the wait for Codex. What is stored is still told, and a
// read is over.
func TestAStopEndsTheWaitForCodex(t *testing.T) {
	for name, c := range map[string]struct {
		operation, status string
		body              any
		told              bool
	}{
		"task.handoff.create":  {"operation", "unknown", creation(), true},
		"task.handoff.message": {"operation", "unavailable", change("task.handoff.message"), false},
		"task.handoff.status":  {"", "unavailable", wire.TaskHandoffStatusRequest{TaskId: "t-0123456789abcdef01234567"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := composed(Rights{See: true, Control: true})
			tasks := asking{r.tasks, make(chan struct{})}
			r.ingress.tasks = func() (Tasks, error) { return tasks, nil }
			method := r.methods()[name]
			raw, err := json.Marshal(c.body)
			if err != nil || !method.Settles {
				t.Fatal("the connector is not told that the call ends by itself", err)
			}
			over, answered := make(chan struct{}), make(chan *envelope.Outcome, 1)
			stands := envelope.WithStop(context.Background(), func(context.Context) bool {
				select {
				case <-over:
					return true
				default:
					return false
				}
			})
			go func() {
				out, _ := method.Handle(stands, envelope.Request{OperationID: c.operation, Body: raw, Ending: over})
				answered <- out
			}()
			<-tasks.began
			close(over)
			select {
			case out := <-answered:
				if out.Status != c.status || (out.Data != nil) != c.told {
					t.Fatal(out.Status, out.Code, string(out.Data))
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the call outlived the Stop")
			}
		})
	}
}

// held is a run whose next operation waits until the test lets it go.
func held(t *testing.T, r *run, name, operation string, body any) (release func(), answered <-chan string) {
	t.Helper()
	inside, resume := make(chan struct{}), make(chan struct{})
	r.tasks.during = func(capability.HandoffCaller) { close(inside); <-resume }
	methods := r.methods()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan string, 1)
	go func() {
		got, _ := methods[name].Handle(context.Background(), envelope.Request{OperationID: operation, Body: raw})
		out <- got.Status
	}()
	<-inside
	var once sync.Once
	release = func() { once.Do(func() { close(resume) }) }
	t.Cleanup(release)
	return release, out
}

// retiring runs Retire aside and waits until it takes no more calls.
func retiring(t *testing.T, ingress *Ingress) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- ingress.Retire(context.Background()) }()
	for deadline := time.Now().Add(5 * time.Second); ; {
		ingress.mu.Lock()
		closed := ingress.closed
		ingress.mu.Unlock()
		if closed {
			return done
		}
		if time.Now().After(deadline) {
			t.Fatal("never closed")
		}
		time.Sleep(time.Millisecond)
	}
}

func pending(t *testing.T, what string, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatal(what, err)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRetireWaitsForAChangeUnderWayAndTakesNoMore(t *testing.T) {
	r := composed(Rights{See: true, Control: true})
	release, answered := held(t, r, "task.handoff.create", "operation", creation())
	retired := retiring(t, r.ingress)
	said(t, call(t, r.methods(), "task.handoff.list", "", struct{}{}, nil), "unavailable", "TASK_UNAVAILABLE")
	pending(t, "retired over a change under way", retired)
	if r.retired.Load() != 0 {
		t.Fatal("the lifetime ended under a change")
	}
	release()
	if err := <-retired; err != nil || r.retired.Load() != 1 || <-answered != "ok" {
		t.Fatal(err, r.retired.Load())
	}
	if err := r.ingress.Retire(context.Background()); err != nil || r.retired.Load() != 1 {
		t.Fatal("the lifetime was ended twice", err, r.retired.Load())
	}
}

// Settle is the first part of the end: it takes no more, waits for the change and
// ends no lifetime. What it could not wait for stays unknown in Retire.
func TestSettleWaitsForAChangeAndEndsNoLifetime(t *testing.T) {
	r := composed(Rights{See: true, Control: true})
	release, answered := held(t, r, "task.handoff.create", "operation", creation())
	settled := make(chan struct{})
	go func() { r.ingress.Settle(context.Background()); close(settled) }()
	select {
	case <-settled:
		t.Fatal("settled over a change under way")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	<-settled
	if <-answered != "ok" || r.retired.Load() != 0 {
		t.Fatal("the lifetime was ended", r.retired.Load())
	}
	said(t, call(t, r.methods(), "task.handoff.list", "", struct{}{}, nil), "unavailable", "TASK_UNAVAILABLE")
	if err := r.ingress.Retire(context.Background()); err != nil || r.retired.Load() != 1 {
		t.Fatal(err, r.retired.Load())
	}
	(*Ingress)(nil).Settle(context.Background())

	r = composed(Rights{See: true, Control: true})
	r.ingress.patience = 20 * time.Millisecond
	release, _ = held(t, r, "task.handoff.create", "operation", creation())
	r.ingress.Settle(context.Background())
	release()
	if err := r.ingress.Retire(context.Background()); !errors.Is(err, task.ErrUnknown) || r.retired.Load() != 1 {
		t.Fatal("a change that outlasted the wait", err, r.retired.Load())
	}
}

// A change taken before the end of the run may still wait to be sent. It then
// sends nothing: no work starts under a Quit. A stop goes on, for it ends work.
func TestAChangeThatWaitsSendsNothingOnceTheRunEnds(t *testing.T) {
	for _, name := range changes {
		t.Run(name, func(t *testing.T) {
			r := composed(Rights{See: true, Control: true})
			inside, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			t.Cleanup(release)
			var before, after error
			r.tasks.during = func(caller capability.HandoffCaller) {
				before = caller(context.Background())
				close(inside)
				<-resume
				after = caller(context.Background())
			}
			raw, err := json.Marshal(change(name))
			if err != nil {
				t.Fatal(err)
			}
			method, answered := r.methods()[name], make(chan struct{})
			go func() {
				defer close(answered)
				_, _ = method.Handle(context.Background(), envelope.Request{OperationID: "operation", Body: raw})
			}()
			<-inside
			retired := retiring(t, r.ingress)
			release()
			<-answered
			if err := <-retired; err != nil {
				t.Fatal(err)
			}
			var want error
			if name != "task.handoff.stop" {
				want = task.ErrUnavailable
			}
			if before != nil || !errors.Is(after, want) {
				t.Fatal(before, after)
			}
		})
	}
}

// A read is not waited for: the end of the lifetime cuts it, and it is joined.
func TestRetireEndsTheLifetimeUnderAReadAndThenJoinsIt(t *testing.T) {
	r := composed(Rights{See: true})
	ending := make(chan struct{})
	r.ingress.retire = func(ctx context.Context, join func(context.Context) bool) error {
		close(ending)
		if !join(ctx) {
			return task.ErrState
		}
		return nil
	}
	release, answered := held(t, r, "task.handoff.catalogue", "", struct{}{})
	retired := retiring(t, r.ingress)
	select {
	case <-ending:
	case <-time.After(5 * time.Second):
		t.Fatal("the end of the lifetime waited for a read")
	}
	pending(t, "retired without joining the read", retired)
	release()
	if err := <-retired; err != nil || <-answered != "ok" {
		t.Fatal(err)
	}
}

// A change that outlasts its wait leaves the end unknown, also when it returns
// after the lifetime ended, and every later Retire says the same.
func TestRetireThatOutlastsAChangeStaysUnknown(t *testing.T) {
	r := composed(Rights{See: true, Control: true})
	r.ingress.patience = 20 * time.Millisecond
	release, _ := held(t, r, "task.handoff.create", "operation", creation())
	r.ingress.retire = func(ctx context.Context, join func(context.Context) bool) error {
		release()
		if !join(ctx) {
			return task.ErrState
		}
		return nil
	}
	for range 2 {
		if err := r.ingress.Retire(context.Background()); !errors.Is(err, task.ErrUnknown) || errors.Is(err, task.ErrState) {
			t.Fatal(err)
		}
	}
}

// What is not under way needs no wait: neither an ended context nor a spent
// budget makes the end of an idle handoff unknown. On one processor nothing that
// the end starts aside runs before it looks.
func TestAnEndWithNothingUnderWayIsKnownWhateverTheContextSays(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, called := range []bool{false, true} {
		for range 50 {
			r := composed(Rights{See: true, Control: true})
			if called {
				said(t, call(t, r.methods(), "task.handoff.create", "operation", creation(), nil), "ok", "")
			}
			r.ingress.total = 0
			joined := false
			r.ingress.retire = func(ctx context.Context, join func(context.Context) bool) error {
				joined = ctx.Err() != nil && join(ctx)
				return nil
			}
			r.ingress.Settle(ended)
			if err := r.ingress.Retire(ended); err != nil || !joined {
				t.Fatal("after a call:", called, "told:", err, "joined:", joined)
			}
		}
	}
}

// A change under way is unknown under an ended context at once, and stays so
// though it returned before the lifetime ended.
func TestAChangeUnderWayIsUnknownToAnEndedContext(t *testing.T) {
	r := composed(Rights{See: true, Control: true})
	release, answered := held(t, r, "task.handoff.create", "operation", creation())
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	r.ingress.Settle(ended)
	release()
	<-answered
	for range 2 {
		if err := r.ingress.Retire(ended); !errors.Is(err, task.ErrUnknown) || r.retired.Load() != 1 {
			t.Fatal(err, r.retired.Load())
		}
	}
}

// A read is no change: whether it was joined is the answer of the end of the
// lifetime alone, which runs in its own time under an ended context too. What
// Shared then says is TestTheScratchOfACallThatWasNotJoinedIsNotCalledJoined.
func TestRetireThatCannotJoinAReadTellsWhatItsEndSaidAndStillEndsTheLifetime(t *testing.T) {
	r := composed(Rights{See: true})
	inside, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	r.tasks.during = func(capability.HandoffCaller) { close(inside); <-release }
	r.ingress.total = 20 * time.Millisecond
	methods := r.methods()
	go func() {
		_, _ = methods["task.handoff.catalogue"].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
	}()
	<-inside
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	r.ingress.retire = func(ctx context.Context, join func(context.Context) bool) error {
		ran = ctx.Err() == nil && !join(ctx)
		return task.ErrState
	}
	err := r.ingress.Retire(ended)
	if !errors.Is(err, task.ErrState) || errors.Is(err, task.ErrUnknown) || !ran {
		t.Fatal(err, ran)
	}
}

// working is a scratch that shows how it was released.
type working struct{ closed []store.SelectedJoins }

func (w *working) Open(context.Context) (store.SelectedScratch, error) {
	return store.SelectedScratch{}, nil
}
func (w *working) Close(_ context.Context, joins store.SelectedJoins) error {
	w.closed = append(w.closed, joins)
	return nil
}

// shutting is a lifetime that shows its one end.
type shutting struct{ shut chan struct{} }

func (s *shutting) Close(context.Context) error { close(s.shut); return nil }

// A call that Retire could not join may still use the scratch, which is then not
// released as joined.
func TestTheScratchOfACallThatWasNotJoinedIsNotCalledJoined(t *testing.T) {
	directory, lifetime := &working{}, &shutting{shut: make(chan struct{})}
	shared := profile.NewShared(directory, func() (*shutting, error) { return lifetime, nil }, context.WithTimeout)
	held, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	tasks := &scripted{during: func(capability.HandoffCaller) { close(held); <-release }}
	ingress := New(Config{Rights: Rights{See: true}, Grants: &granting{}, Budget: deadlines(), Retire: shared.Retire, Open: unopened})
	ingress.tasks = func() (Tasks, error) { _, err := shared.Open(); return tasks, err }
	ingress.total = 50 * time.Millisecond
	methods := ingress.Methods(nil, (&connector{}).slot())
	go func() {
		_, _ = methods["task.handoff.catalogue"].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
	}()
	<-held
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ingress.Retire(ended); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("a call that was not joined was not told", err)
	}
	select {
	case <-lifetime.shut:
	case <-time.After(5 * time.Second):
		t.Fatal("the lifetime did not end under it")
	}
	_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
	if directory.closed[0].ReadHandlersDrained {
		t.Fatal("the scratch of a call still under way was called joined", directory.closed)
	}
}
