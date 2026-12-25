package codex

// Controlled pipe tests of the one interrupt this producer sends. No account,
// native host, installed tool or live provider is qualified.
import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func interruptQualification(s Selection) InterruptQualification {
	return InterruptQualification{Selection: s, Witness: InterruptSchemaWitness{Kind: InterruptSchemaKind, Protocol: s.Protocol, BaseSchemaSHA256: s.SchemaSHA256, SchemaSHA256: strings.Repeat("f", 64)}}
}

func cancelDispatch(s Selection, id string) client.Dispatch {
	d := messageDispatch(s, id)
	d.Intent.Action, d.Message = task.Cancel, ""
	return d
}

func cancelResponse(f *pipeFixture, q fixtureRequest) (any, bool) {
	if q.method == "turn/interrupt" {
		return map[string]any{}, false
	}
	return messageResponse(f, q)
}

func newCancelFixture(t *testing.T) (*Client, *pipeFixture) {
	t.Helper()
	s := testSelection()
	f := &pipeFixture{selection: s}
	f.valid.Store(true)
	f.handle = func(q fixtureRequest) (any, bool) { return cancelResponse(f, q) }
	c, err := New(Options{Selection: s, Interrupt: interruptQualification(s), Boundary: f, Now: func() time.Time { return s.GrantedAt.Add(time.Minute) }, Recheck: func(context.Context, task.Binding) error { return nil }, RecheckDispatch: fixtureDispatchCheck})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c, f
}

// requireNoCancelRetry holds that uncertainty stops every later mutation.
func requireNoCancelRetry(t *testing.T, c *Client, f *pipeFixture, d client.Dispatch) {
	t.Helper()
	interrupts, launches := len(f.seen("turn/interrupt")), f.launches.Load()
	for _, next := range []client.Dispatch{d, cancelDispatch(c.selection, "new-after-unknown")} {
		r, err := c.Cancel(context.Background(), next, func(task.Reference) error { t.Error("replay callback"); return nil })
		if err != nil || r.State != task.Uncertain || r.Reference != d.Intent.Expected || r.CancelRequested {
			t.Fatalf("uncertainty fence lost: %+v %v", r, err)
		}
	}
	steered, _ := c.Message(context.Background(), messageDispatch(c.selection, "steer-after-cancel"), func(task.Reference) error { return nil })
	created, _ := c.Create(context.Background(), dispatch(c.selection, "create-after-cancel"), func(task.Reference) error { return nil })
	if steered.State != task.Uncertain || created.State != task.Uncertain || len(f.seen("turn/interrupt")) != interrupts || len(f.seen("turn/steer")) != 0 || len(f.seen("thread/start")) != 0 || f.launches.Load() != launches {
		t.Fatal("interrupt uncertainty permitted another effect or connection")
	}
	if _, err := c.Supports(context.Background(), c.selection.Binding); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("uncertain capability resurrected")
	}
}

func TestSourceOnlyCancelInterruptsExactActiveTurnOnce(t *testing.T) {
	// A task started through a connector has no initiating conversation.
	for name, origin := range map[string]task.Parent{"parent": {ThreadID: "initiator", TurnID: "initiator-turn"}, "parentless": {}} {
		t.Run(name, func(t *testing.T) {
			c, f := newCancelFixture(t)
			d := cancelDispatch(c.selection, "cancel-exact")
			d.Intent.Parent = origin
			var checked []task.Intent
			c.dispatchRecheck = func(_ context.Context, i task.Intent) error { checked = append(checked, i); return nil }
			caps, err := c.Supports(context.Background(), c.selection.Binding)
			if err != nil || caps != (task.Capabilities{Create: true, Message: true, Cancel: true}) || len(checked) != 0 {
				t.Fatalf("cancel capabilities: %+v %v", caps, err)
			}
			var refs []task.Reference
			r, err := c.Dispatch(context.Background(), d, func(ref task.Reference) error { refs = append(refs, ref); return nil })
			if err != nil || r != (task.Receipt{State: task.Known, Reference: completeRef(), Lifecycle: task.Running, CancelRequested: true}) || !reflect.DeepEqual(refs, []task.Reference{completeRef()}) {
				t.Fatalf("interrupt ACK: %+v %v refs %+v", r, err, refs)
			}
			sent := f.seen("turn/interrupt")
			if len(sent) != 1 || len(sent[0].params) != 2 || !equals(sent[0].params, "threadId", "thread-exact") || !equals(sent[0].params, "turnId", "turn-exact") {
				t.Fatal("interrupt did not name the exact turn once", sent)
			}
			if !reflect.DeepEqual(checked, []task.Intent{d.Intent}) || len(f.seen("turn/start")) != 0 || len(f.seen("thread/start")) != 0 || len(f.seen("turn/steer")) != 0 || len(f.seen("thread/items/list")) != 0 || f.launches.Load() != 1 {
				t.Fatal("wrong owner, effect, transcript read or connection")
			}
			again, _ := c.Cancel(context.Background(), d, func(task.Reference) error { t.Error("replay callback"); return nil })
			d.Intent.Digest = strings.Repeat("e", 64)
			conflict, _ := c.Cancel(context.Background(), d, func(task.Reference) error { return nil })
			if again.State != task.Uncertain || again.CancelRequested || conflict.State != task.Rejected || conflict.Code != "CODEX_OPERATION_CONFLICT" || conflict.CancelRequested || len(f.seen("turn/interrupt")) != 1 {
				t.Fatal("same operation wrote twice", again, conflict)
			}
		})
	}
}

func TestSourceOnlyCancelRejectsBeforeEffect(t *testing.T) {
	for _, mode := range []string{"wrong-action", "message", "no-operation", "no-admission", "wrong-task", "half-parent", "wrong-binding", "incomplete", "vendor-id", "no-progress", "thread", "missing", "completed", "failed", "interrupted", "unknown-status", "another-active", "grant", "physical", "expired", "capacity"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newCancelFixture(t)
			d := cancelDispatch(c.selection, "reject-cancel")
			progress := func(task.Reference) error { t.Error("unstarted lineage"); return nil }
			switch mode {
			case "wrong-action":
				d.Intent.Action = task.Message
			case "message":
				d.Message = "stop"
			case "no-operation":
				d.Intent.OperationID = ""
			case "no-admission":
				d.Intent.Admission = task.AdmissionBinding{}
			case "wrong-task":
				d.Intent.Admission.TaskID = "another-task"
			case "half-parent":
				d.Intent.Parent.TurnID = ""
			case "wrong-binding":
				d.Intent.Binding.HostID = "another-host"
			case "incomplete":
				d.Intent.Expected.TurnID = ""
			case "vendor-id":
				d.Intent.Expected.TurnID = "invalid/id"
			case "no-progress":
				progress = nil
			case "physical":
				f.valid.Store(false)
			case "grant":
				c.recheck = func(context.Context, task.Binding) error { return task.ErrIdentity }
			case "expired":
				c.now = func() time.Time { return c.selection.ExpiresAt }
			case "capacity":
				for n := range maxOperations {
					c.used["retained-"+strconv.Itoa(n)] = [32]byte{}
				}
			}
			f.handle = func(q fixtureRequest) (any, bool) {
				v, drop := cancelResponse(f, q)
				m, _ := v.(map[string]any)
				if q.method == "thread/read" && mode == "thread" {
					m["thread"].(map[string]any)["id"] = "another-thread"
				}
				if q.method == "thread/turns/list" {
					row := m["data"].([]any)[0].(map[string]any)
					switch mode {
					case "missing":
						m["data"] = []any{}
					case "completed", "failed", "interrupted", "unknown-status":
						row["status"] = mode
					case "another-active":
						row["id"] = "another-turn"
					}
				}
				return v, drop
			}
			r, err := c.Cancel(context.Background(), d, progress)
			if err != nil || r.State != task.Rejected || r.CancelRequested || len(f.seen("turn/interrupt")) != 0 {
				t.Fatalf("unqualified interrupt: %+v %v", r, err)
			}
		})
	}
}

// The live selection of a running turn: whatever its thread says by now of the model,
// the project and the folder, and whatever Codex lists that this client cannot read, a
// stop of exactly this turn is sent. Refused, every later press would meet the same.
func TestSourceOnlyCancelOverALiveSelectionProvesOnlyTheThreadAndTheTurn(t *testing.T) {
	for _, mode := range []string{"project", "writer", "model", "lists", "unreadable-turn", "later-page"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newCancelFixture(t)
			if c.selection.StopOnly {
				t.Fatal("not a live selection")
			}
			if caps, err := c.Supports(context.Background(), c.selection.Binding); err != nil || !caps.Cancel || !caps.Message {
				t.Fatal(caps, err)
			}
			f.handle = func(q fixtureRequest) (any, bool) {
				v, drop := cancelResponse(f, q)
				m, _ := v.(map[string]any)
				switch q.method {
				case "model/list", "project/list":
					if mode == "lists" {
						m["data"] = []any{}
					}
				case "thread/read":
					thread := m["thread"].(map[string]any)
					switch mode {
					case "project":
						thread["projectId"] = "another-project"
					case "writer":
						thread["cwd"] = "/other/writer"
					case "model":
						thread["model"] = "another-model"
					}
				case "thread/turns/list":
					row := m["data"].([]any)[0]
					switch mode {
					case "unreadable-turn":
						m["data"] = []any{map[string]any{"id": "another-turn", "status": "of a later Codex"}, row}
					case "later-page":
						if string(q.params["cursor"]) == "null" {
							m["data"], m["nextCursor"] = []any{map[string]any{"id": "another-turn", "status": "completed"}}, "more"
						}
					}
				}
				return v, drop
			}
			r, err := c.Cancel(context.Background(), cancelDispatch(c.selection, "live-stop"), func(task.Reference) error { return nil })
			sent := f.seen("turn/interrupt")
			if err != nil || r.State != task.Known || !r.CancelRequested || len(sent) != 1 || !equals(sent[0].params, "threadId", "thread-exact") || !equals(sent[0].params, "turnId", "turn-exact") {
				t.Fatalf("the running turn was not stopped: %+v %v", r, err)
			}
			if mode == "project" || mode == "writer" || mode == "model" || mode == "lists" {
				if r, err := c.Message(context.Background(), messageDispatch(c.selection, "live-message"), func(task.Reference) error { t.Error("unproven message"); return nil }); err != nil || r.State != task.Rejected || len(f.seen("turn/steer")) != 0 {
					t.Fatalf("a message lost its proof: %+v %v", r, err)
				}
			}
		})
	}
}

// One turn runs in a thread. A newer one that runs ended the named one. An older one
// that is still listed so did not, for the named one began after it, and refusing over
// it would refuse every press. Where the order is not proven no age is known.
func TestSourceOnlyCancelWeighsAnotherRunningTurnByItsAge(t *testing.T) {
	own := map[string]any{"id": "turn-exact", "status": "inProgress"}
	other := map[string]any{"id": "another-turn", "status": "inProgress"}
	unreadable := map[string]any{"id": "another-turn", "status": "of a later Codex"}
	for name, tc := range map[string]struct {
		pages   [][]any
		ordered bool
		sent    int
	}{
		"newer":                     {pages: [][]any{{other, own}}, ordered: true},
		"newer, on the page before": {pages: [][]any{{other}, {own}}, ordered: true},
		"newer and unreadable":      {pages: [][]any{{unreadable, own}}, ordered: true, sent: 1},
		"older":                     {pages: [][]any{{own, other}}, ordered: true, sent: 1},
		"older, on the next page":   {pages: [][]any{{own}, {other}}, ordered: true, sent: 1},
		"listed before, no order":   {pages: [][]any{{other, own}}, sent: 1},
		"listed after, no order":    {pages: [][]any{{own, other}}, sent: 1},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := newCancelFixture(t)
			if tc.ordered {
				c.followup = followupQualification(c.selection)
			}
			f.handle = func(q fixtureRequest) (any, bool) {
				if q.method != "thread/turns/list" {
					return cancelResponse(f, q)
				}
				page, more := 0, any(nil)
				if string(q.params["cursor"]) != "null" {
					page = 1
				} else if len(tc.pages) > 1 {
					more = "more"
				}
				return map[string]any{"data": tc.pages[page], "nextCursor": more}, false
			}
			r, err := c.Cancel(context.Background(), cancelDispatch(c.selection, "weighed-stop"), func(task.Reference) error { return nil })
			if err != nil || len(f.seen("turn/interrupt")) != tc.sent || (r.State == task.Known) != (tc.sent == 1) || tc.sent == 0 && r.Code != "CODEX_ACTIVE_TURN_REQUIRED" {
				t.Fatalf("stop beside another running turn: %+v %v", r, err)
			}
			for _, q := range f.seen("thread/turns/list") {
				if _, asked := q.params["sortDirection"]; asked != tc.ordered || asked && !equals(q.params, "sortDirection", "desc") {
					t.Fatal("the order was not asked for as it is proven", q.params)
				}
			}
		})
	}
}

func TestSourceOnlyCancelUncertaintyFencesEveryMutation(t *testing.T) {
	for _, mode := range []string{"lost-reply", "rpc-error", "not-an-object", "rpc-id", "callback", "panic", "grant", "physical", "expiry", "epoch"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newCancelFixture(t)
			d := cancelDispatch(c.selection, "uncertain-cancel")
			switch mode {
			case "rpc-id":
				f.badID = "turn/interrupt"
			case "rpc-error":
				f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
					if q.method != "turn/interrupt" {
						return nil
					}
					raw, _ := json.Marshal(map[string]any{"id": q.id, "error": map[string]any{"code": -32600, "message": "no active turn"}})
					if err := fixtureSend(conn, 1, raw); err != nil {
						return err
					}
					return errors.New("fixture completed its error response")
				}
			}
			f.handle = func(q fixtureRequest) (any, bool) {
				if q.method == "turn/interrupt" {
					switch mode {
					case "lost-reply":
						return nil, true
					case "not-an-object":
						return true, false
					}
				}
				return cancelResponse(f, q)
			}
			r, err := c.Cancel(context.Background(), d, func(task.Reference) error {
				switch mode {
				case "callback":
					return task.ErrUnknown
				case "panic":
					panic("controlled persistence failure")
				case "grant":
					c.recheck = func(context.Context, task.Binding) error { return task.ErrIdentity }
				case "physical":
					f.valid.Store(false)
				case "expiry":
					c.now = func() time.Time { return c.selection.ExpiresAt }
				case "epoch":
					c.connection.epoch.Add(1)
				}
				return nil
			})
			if err != nil || r.State != task.Uncertain || r.Reference != completeRef() || r.CancelRequested || len(f.seen("turn/interrupt")) != 1 {
				t.Fatalf("uncertain interrupt: %+v %v", r, err)
			}
			c.now = func() time.Time { return c.selection.GrantedAt.Add(time.Minute) }
			c.recheck = func(context.Context, task.Binding) error { return nil }
			f.valid.Store(true)
			requireNoCancelRetry(t, c, f, d)
		})
	}
}

func TestSourceOnlyCancelPreWriteGuard(t *testing.T) {
	for _, mode := range []string{"refuse", "completion", "account-updated", "missing-hook"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newCancelFixture(t)
			ready := make(chan net.Conn, 1)
			var captured sync.Once
			f.beforeReply = func(_ fixtureRequest, peer net.Conn, _ *bufio.Reader) error {
				captured.Do(func() { ready <- peer })
				return nil
			}
			if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil {
				t.Fatal(err)
			}
			peer := <-ready
			c.dispatchRecheck = func(context.Context, task.Intent) error {
				switch mode {
				case "refuse":
					return task.ErrIdentity
				case "completion":
					return completionNotice(peer, c, completeRef())
				case "account-updated":
					return epochNotice(peer, c.connection, "account/updated")
				}
				return nil
			}
			if mode == "missing-hook" {
				c.dispatchRecheck = nil
			}
			d := cancelDispatch(c.selection, "guarded-cancel")
			r, err := c.Cancel(context.Background(), d, func(task.Reference) error { t.Error("unwritten lineage"); return nil })
			if err != nil || r.State != task.Uncertain || r.Reference != completeRef() || r.CancelRequested || len(f.seen("turn/interrupt")) != 0 {
				t.Fatalf("prewrite guard leaked an interrupt: %+v %v", r, err)
			}
			requireNoCancelRetry(t, c, f, d)
		})
	}
}

func TestSourceOnlyCancelCannotBypassMutationWriteGuard(t *testing.T) {
	c, f := newCancelFixture(t)
	if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil {
		t.Fatal(err)
	}
	_, err := c.connection.request(context.Background(), "turn/interrupt", map[string]any{"threadId": "thread-exact", "turnId": "turn-exact"})
	if !errors.Is(err, task.ErrUnsupported) || len(f.seen("turn/interrupt")) != 0 {
		t.Fatal("unguarded raw interrupt permitted", err)
	}
}

func TestSourceOnlyStoppedTurnCanBeFollowedUp(t *testing.T) {
	c, f := newCancelFixture(t)
	c.followup = followupQualification(c.selection)
	f.handle = func(q fixtureRequest) (any, bool) { return cancelResponse(f, q) }
	stopped, err := c.Cancel(context.Background(), cancelDispatch(c.selection, "stop"), func(task.Reference) error { return nil })
	if err != nil || stopped.State != task.Known {
		t.Fatal(stopped, err)
	}
	f.handle = parentStatus(f, "interrupted", "interrupted")
	r, err := c.Continue(context.Background(), followupDispatch(c.selection, "after-stop"), func(task.Reference) error { return nil })
	if err != nil || r.State != task.Known || r.Reference != followupRef() || len(f.seen("turn/interrupt")) != 1 || len(f.seen("turn/start")) != 1 {
		t.Fatalf("stopped turn not followed up: %+v %v", r, err)
	}
}

// The vendor may report the interrupted turn before it answers the request or
// after it; both reports belong to the turn that was stopped.
func TestSourceOnlyCancelKeepsOriginalObservedDispatch(t *testing.T) {
	c, f := newCancelFixture(t)
	var events []task.ExecutionEvent
	created, err := c.DispatchObserved(context.Background(), dispatch(c.selection, "original-create"), func(task.Reference) error { return nil }, func(_ context.Context, e task.ExecutionEvent) error { events = append(events, e); return nil })
	if err != nil || created.State != task.Known {
		t.Fatal(created, err)
	}
	f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
		if q.method != "turn/interrupt" {
			return nil
		}
		return sendEvent(conn, "turn/completed", turnParams("turn-exact", "interrupted"))
	}
	original := c.events
	stopped, err := c.DispatchObserved(context.Background(), cancelDispatch(c.selection, "observed-cancel"), func(task.Reference) error { return nil }, func(context.Context, task.ExecutionEvent) error {
		t.Error("interrupt replaced the original event owner")
		return nil
	})
	if err != nil || stopped.State != task.Known || !stopped.CancelRequested {
		t.Fatal(stopped, err)
	}
	if c.events != original {
		t.Fatal("interrupt replaced the original event sink")
	}
	// The reply follows the notice on one reader, so the notice is consumed.
	if len(events) != 1 || events[0].DispatchID != "original-create" || events[0].ReportedLifecycle != task.Interrupted {
		t.Fatal("end of the stopped turn lost its dispatch", events)
	}
}

func TestSourceOnlyCancelUnqualifiedIsRefusedWithoutHost(t *testing.T) {
	c, f := newFixture(t)
	d := cancelDispatch(c.selection, "unqualified-cancel")
	progress := func(task.Reference) error { t.Error("unqualified lineage"); return nil }
	record := func(context.Context, task.ExecutionEvent) error { return nil }
	for _, call := range []func() (task.Receipt, error){
		func() (task.Receipt, error) { return c.Cancel(context.Background(), d, progress) },
		func() (task.Receipt, error) { return c.Dispatch(context.Background(), d, progress) },
		func() (task.Receipt, error) { return c.DispatchObserved(context.Background(), d, progress, record) },
	} {
		r, err := call()
		if !errors.Is(err, task.ErrUnsupported) || r.State != task.Rejected || r.Code != "TASK_CONTROL_NOT_QUALIFIED" {
			t.Fatalf("unqualified interrupt: %+v %v", r, err)
		}
	}
	if f.launches.Load() != 0 || f.checks.Load() != 0 {
		t.Fatal("unqualified interrupt reached the host")
	}
	if caps, err := c.Supports(context.Background(), c.selection.Binding); err != nil || caps.Cancel {
		t.Fatal("unqualified interrupt advertised", caps, err)
	}
}

func TestSourceOnlyInterruptQualificationBindsWholeSelection(t *testing.T) {
	s := testSelection()
	options := func(q InterruptQualification) Options {
		return Options{Selection: s, Interrupt: q, Boundary: &pipeFixture{selection: s}, Now: time.Now, Recheck: func(context.Context, task.Binding) error { return nil }}
	}
	if _, err := New(options(interruptQualification(s))); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*InterruptQualification){
		"selection":      func(q *InterruptQualification) { q.Selection.ExpiresAt = q.Selection.ExpiresAt.Add(time.Second) },
		"kind":           func(q *InterruptQualification) { q.Witness.Kind = FollowupSchemaKind },
		"protocol":       func(q *InterruptQualification) { q.Witness.Protocol = "v1" },
		"baseline":       func(q *InterruptQualification) { q.Witness.BaseSchemaSHA256 = strings.Repeat("e", 64) },
		"same-digest":    func(q *InterruptQualification) { q.Witness.SchemaSHA256 = q.Witness.BaseSchemaSHA256 },
		"invalid-digest": func(q *InterruptQualification) { q.Witness.SchemaSHA256 = "invalid" },
	} {
		t.Run(name, func(t *testing.T) {
			q := interruptQualification(s)
			change(&q)
			if c, err := New(options(q)); c != nil || !errors.Is(err, task.ErrInvalid) {
				t.Fatal("unbound interrupt witness accepted", err)
			}
		})
	}
}

// verifyHook runs before each verification of the fixture's boundary.
type verifyHook struct {
	Boundary
	before func()
}

func (h verifyHook) Verify(ctx context.Context, s Selection) error {
	h.before()
	return h.Boundary.Verify(ctx, s)
}

// The end of a stopped turn usually follows the reply at once, while the
// acknowledgement is still being verified. The journal records it and the
// connection lives.
func TestSourceOnlyCancelRecordsTheEndThatFollowsTheReply(t *testing.T) {
	c, f := newCancelFixture(t)
	status := "inProgress"
	f.handle = func(q fixtureRequest) (any, bool) {
		v, drop := cancelResponse(f, q)
		if q.method == "thread/turns/list" {
			v.(map[string]any)["data"].([]any)[0].(map[string]any)["status"] = status
		}
		return v, drop
	}
	var vendor net.Conn
	f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
		if q.method == "turn/interrupt" {
			vendor = conn
		}
		return nil
	}
	service, route := journaledTask(t, c)(1, "farol-turn")
	ctx := context.Background()
	if created, err := service.Create(ctx, journaledCreate(c)); err != nil || created.Receipt.State != task.Known {
		t.Fatal(created, err)
	}
	ended := false
	c.boundary = verifyHook{c.boundary, func() {
		// The acknowledgement is published: only its verification remains.
		op, err := route.LookupRetained(ctx, "stop")
		if ended || err != nil || op == nil || op.Lineage != completeRef() || op.Settled {
			return
		}
		ended, status = true, "interrupted"
		if err := sendEvent(vendor, "turn/completed", turnParams("turn-exact", "interrupted")); err != nil {
			t.Error(err)
		}
		// The reader takes a second notice only once it has handled the first.
		_ = sendEvent(vendor, "thread/status/changed", map[string]any{})
	}}
	stopped, err := service.CancelExact(ctx, tasksvc.CancelExactCommand{OperationID: "stop", TaskID: "task-exact", ExpectedDispatchID: "create", ExpectedReference: completeRef()})
	if err != nil || !ended || stopped.Receipt.State != task.Known || !stopped.Receipt.CancelRequested {
		t.Fatal(ended, stopped, err)
	}
	if c.connection.lost.Load() {
		t.Fatal("end of the stopped turn ended the connection")
	}
	op, err := route.LookupRetained(ctx, "create")
	if err != nil || len(op.Events.Events) != 1 || op.Events.Events[0].ReportedLifecycle != task.Interrupted {
		t.Fatal("end of the stopped turn not recorded", op, err)
	}
	observed, err := service.Status(ctx, tasksvc.StatusQuery{TaskID: "task-exact"})
	if err != nil || observed.Task.Lifecycle != task.Interrupted || !observed.Task.CancelRequested {
		t.Fatal(observed, err)
	}
}

// The producer under the real Task service, owner and journal keeps a stop as
// three facts: requested, acknowledged and, only by observation, ended.
func TestSourceOnlyCancelThroughTaskServiceAndJournal(t *testing.T) {
	c, f := newCancelFixture(t)
	status := "inProgress"
	f.handle = func(q fixtureRequest) (any, bool) {
		v, drop := cancelResponse(f, q)
		if q.method == "thread/turns/list" {
			v.(map[string]any)["data"].([]any)[0].(map[string]any)["status"] = status
		}
		return v, drop
	}
	service, route := journaledTask(t, c)(1, "farol-turn")
	ctx := context.Background()
	created, err := service.Create(ctx, journaledCreate(c))
	if err != nil || created.Receipt.State != task.Known {
		t.Fatal(created, err)
	}
	stop := tasksvc.CancelExactCommand{OperationID: "stop", TaskID: "task-exact", ExpectedDispatchID: "create", ExpectedReference: completeRef()}
	stopped, err := service.CancelExact(ctx, stop)
	if err != nil || stopped.Receipt.State != task.Known || !stopped.Receipt.CancelRequested {
		t.Fatal(stopped, err)
	}
	snapshot, err := route.Read(ctx, "task-exact")
	if err != nil || snapshot.Pending != "" || snapshot.Task.Lifecycle != task.Running || !snapshot.Task.CancelRequested || snapshot.Task.Admission.State != task.AdmissionRevoked {
		t.Fatal("acknowledgement taken as the end, or control kept", snapshot, err)
	}
	status = "interrupted"
	observed, err := service.Status(ctx, tasksvc.StatusQuery{TaskID: "task-exact"})
	if err != nil || observed.Task.Lifecycle != task.Interrupted || !observed.Task.CancelRequested || observed.Task.Admission.State != task.AdmissionRevoked {
		t.Fatal(observed, err)
	}
	repeated, err := service.CancelExact(ctx, stop)
	if err != nil || repeated.Receipt != stopped.Receipt || len(f.seen("turn/interrupt")) != 1 {
		t.Fatal("repeated stop reached the provider", repeated, err)
	}
}

// The end may be reported while the client is idle and the vendor's history can
// still list the turn as running: no control of it is sent then.
func TestSourceOnlyControlOfATurnSeenToEndIsRefused(t *testing.T) {
	for _, action := range []task.Action{task.Message, task.Cancel} {
		t.Run(string(action), func(t *testing.T) {
			c, f := newCancelFixture(t)
			told := false
			f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
				if told || q.method != "project/list" {
					return nil
				}
				told = true
				return sendEvent(conn, "turn/completed", turnParams("turn-exact", "completed"))
			}
			if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil || !told {
				t.Fatal(told, err)
			}
			d := messageDispatch(c.selection, "after-end")
			if action == task.Cancel {
				d = cancelDispatch(c.selection, "after-end")
			}
			r, err := c.Dispatch(context.Background(), d, func(task.Reference) error { t.Error("ended turn lineage"); return nil })
			if err != nil || r.State != task.Rejected || r.Code != "CODEX_ACTIVE_TURN_REQUIRED" || len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != 0 {
				t.Fatalf("control of an ended turn: %+v %v", r, err)
			}
			if err := c.Close(context.Background()); err != nil || c.Ended() != completeRef() {
				t.Fatal("a closed client lost the end it was told", c.Ended(), err)
			}
		})
	}
}
