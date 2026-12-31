package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerevents "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestSourceOnlySelectedCreateAndObserve(t *testing.T) {
	c, f := newFixture(t)
	if f.checks.Load() != 0 || f.launches.Load() != 0 {
		t.Fatal("constructor performed host operations")
	}
	caps, err := c.Supports(context.Background(), c.selection.Binding)
	if err != nil || caps != (task.Capabilities{Create: true, Message: true}) {
		t.Fatalf("capabilities: %+v %v", caps, err)
	}
	var refs []task.Reference
	r, err := c.Create(context.Background(), dispatch(c.selection, "operation-one"), func(ref task.Reference) error { refs = append(refs, ref); return nil })
	if err != nil || r.State != task.Known || r.Reference != completeRef() || r.Lifecycle != task.Running {
		t.Fatalf("create: %+v %v", r, err)
	}
	if !reflect.DeepEqual(refs, []task.Reference{{ThreadID: "thread-exact"}, completeRef()}) {
		t.Fatalf("lineage: %+v", refs)
	}
	if f.launches.Load() != 1 || len(f.seen("thread/start")) != 1 || len(f.seen("turn/start")) != 1 {
		t.Fatal("wrong proxy/effect count")
	}
	start := f.seen("thread/start")[0].params
	turn := f.seen("turn/start")[0].params
	if !equals(start, "projectId", c.selection.Binding.ProjectID) || !equals(start, "cwd", c.selection.Binding.Writer.Path) || !equals(start, "model", c.selection.Binding.Model) {
		t.Fatal("thread route not exact")
	}
	if fallback, ok := boolean(start, "allowProviderModelFallback"); !ok || fallback {
		t.Fatal("model fallback enabled")
	}
	if ephemeral, ok := boolean(start, "ephemeral"); !ok || ephemeral {
		t.Fatal("persistent thread not requested")
	}
	policy, ok := object(turn, "sandboxPolicy")
	network, haveNetwork := boolean(policy, "networkAccess")
	roots, haveRoots := array(policy, "writableRoots", 1)
	if !equals(turn, "threadId", "thread-exact") || !equals(turn, "effort", "high") || !ok || !haveNetwork || network || !haveRoots || string(roots[0]) != `"/fixture/writer"` {
		t.Fatal("turn policy not exact")
	}
	o, err := c.Observe(context.Background(), c.selection.Binding, completeRef())
	if err != nil || o.Reference != completeRef() || o.Lifecycle != task.Completed || o.Result != "source-only final" {
		t.Fatalf("observe: %+v %v", o, err)
	}
	if f.launches.Load() != 1 {
		t.Fatal("observation reconnected")
	}
}
func TestSourceOnlyUnsupportedControlsDoNotLaunch(t *testing.T) {
	c, f := newFixture(t)
	d := dispatch(c.selection, "unsupported")
	for _, method := range []task.Action{task.Continue, task.Cancel} {
		var r task.Receipt
		var err error
		switch method {
		case task.Continue:
			r, err = c.Continue(context.Background(), d, nil)
		case task.Cancel:
			r, err = c.Cancel(context.Background(), d, nil)
		}
		if !errors.Is(err, task.ErrUnsupported) || r.State != task.Rejected {
			t.Fatalf("%s: %+v %v", method, r, err)
		}
	}
	if f.launches.Load() != 0 || f.checks.Load() != 0 {
		t.Fatal("unsupported control reached boundary")
	}
}
func TestSourceOnlyRecheckAfterThreadPreventsTurn(t *testing.T) {
	for _, mode := range []string{"physical", "grant", "expiry"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newFixture(t)
			valid := true
			now := c.now()
			c.recheck = func(context.Context, task.Binding) error {
				if !valid {
					return task.ErrIdentity
				}
				return nil
			}
			c.now = func() time.Time { return now }
			r, _ := c.Create(context.Background(), dispatch(c.selection, "changed-selection"), func(task.Reference) error {
				switch mode {
				case "physical":
					f.valid.Store(false)
				case "grant":
					valid = false
				case "expiry":
					now = c.selection.ExpiresAt
				}
				return nil
			})
			if r.State != task.Uncertain || r.Reference.ThreadID != "thread-exact" || len(f.seen("turn/start")) != 0 {
				t.Fatalf("changed selection: %+v", r)
			}
		})
	}
}
func TestSourceOnlyOperationFenceRetainsAndRejectsConflict(t *testing.T) {
	c, f := newFixture(t)
	d := dispatch(c.selection, "operation-fence")
	first, _ := c.Create(context.Background(), d, func(task.Reference) error { return nil })
	if first.State != task.Known {
		t.Fatal(first)
	}
	again, _ := c.Create(context.Background(), d, func(task.Reference) error { t.Fatal("replay callback"); return nil })
	if again.State != task.Uncertain {
		t.Fatal(again)
	}
	d.Message = "changed source-only request"
	conflict, _ := c.Create(context.Background(), d, func(task.Reference) error { return nil })
	if conflict.State != task.Rejected || conflict.Code != "CODEX_OPERATION_CONFLICT" {
		t.Fatal(conflict)
	}
	if len(f.seen("thread/start")) != 1 || len(f.seen("turn/start")) != 1 {
		t.Fatal("replayed provider effect")
	}
}

func TestSourceOnlyPanicInProgressRemainsUnknown(t *testing.T) {
	c, f := newFixture(t)
	r, _ := c.Create(context.Background(), dispatch(c.selection, "panic-callback"), func(task.Reference) error { panic("source-only callback failure") })
	if r.State != task.Uncertain || len(f.seen("turn/start")) != 0 {
		t.Fatal("panic broke the mutation fence")
	}
}
func TestSourceOnlyConcurrentOperationReplaysNeverDispatchTwice(t *testing.T) {
	c, f := newFixture(t)
	d := dispatch(c.selection, "same-concurrent-operation")
	var wg sync.WaitGroup
	states := make(chan task.ReceiptState, 2)
	for range 2 {
		wg.Go(func() {
			r, _ := c.Create(context.Background(), d, func(task.Reference) error { return nil })
			states <- r.State
		})
	}
	wg.Wait()
	close(states)
	known := 0
	unknown := 0
	for s := range states {
		if s == task.Known {
			known++
		}
		if s == task.Uncertain {
			unknown++
		}
	}
	if known != 1 || unknown != 1 || len(f.seen("thread/start")) != 1 || len(f.seen("turn/start")) != 1 {
		t.Fatal("concurrent operation fence failed")
	}
}
func TestSourceOnlyCallerCancellationDoesNotReconnect(t *testing.T) {
	c, f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.beforeReply = func(q fixtureRequest, _ net.Conn, _ *bufio.Reader) error {
		if q.method == "thread/start" {
			cancel()
		}
		return nil
	}
	r, _ := c.Create(ctx, dispatch(c.selection, "cancelled-request"), func(task.Reference) error { return nil })
	if r.State != task.Uncertain {
		t.Fatal("cancelled possible mutation lost uncertainty")
	}
	_, _ = c.Supports(context.Background(), c.selection.Binding)
	if f.launches.Load() != 1 || len(f.seen("turn/start")) != 0 {
		t.Fatal("cancellation caused reconnect/effect")
	}
}

func TestSourceOnlyRPCErrorAfterPossibleMutationIsUnknown(t *testing.T) {
	c, f := newFixture(t)
	f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
		if q.method != "turn/start" {
			return nil
		}
		raw, _ := json.Marshal(map[string]any{"id": q.id, "error": map[string]any{"code": -32603, "message": "synthetic source-only error"}})
		if err := fixtureSend(conn, 1, raw); err != nil {
			return err
		}
		return errors.New("fixture completed its error response")
	}
	r, _ := c.Create(context.Background(), dispatch(c.selection, "rpc-error"), func(task.Reference) error { return nil })
	if r.State != task.Uncertain || r.Reference != (task.Reference{ThreadID: "thread-exact"}) {
		t.Fatalf("RPC error misclassified: %+v", r)
	}
	again, _ := c.Create(context.Background(), dispatch(c.selection, "after-rpc-error"), func(task.Reference) error { return nil })
	if again.State != task.Uncertain || len(f.seen("thread/start")) != 1 || len(f.seen("turn/start")) != 1 {
		t.Fatal("RPC error authorized mutation retry")
	}
}
func TestSourceOnlyFullLocalOperationFenceHasNoEffect(t *testing.T) {
	c, f := newFixture(t)
	for i := 0; i < maxOperations; i++ {
		c.used[strings.Repeat("x", i/128)+string(rune(i%128))] = [32]byte{}
	}
	r, _ := c.Create(context.Background(), dispatch(c.selection, "over-capacity"), func(task.Reference) error { t.Fatal("capacity callback"); return nil })
	if r.State != task.Rejected || r.Code != "CODEX_OPERATION_CAPACITY" || f.launches.Load() != 0 {
		t.Fatal("full fence dispatched or evicted an operation")
	}
}

// journaledTask opens one task journal for the client and returns each new turn
// over it.
func journaledTask(t *testing.T, c *Client) func(epoch uint64, turn string) (capability.HandoffTurn, *taskrepo.Route) {
	t.Helper()
	// Its tasks have no Chat parent: they are handed off ones.
	c.message = messageQualification(c.selection)
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	identity := info.Sys().(*syscall.Stat_t)
	journal, err := taskrepo.OpenFilesystem(taskrepo.FilesystemRoot{ProfileID: c.selection.Binding.ProfileID, Path: directory, Device: uint64(identity.Dev), Inode: identity.Ino})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })
	owner, err := taskrepo.New(journal, "task-exact")
	if err != nil {
		t.Fatal(err)
	}
	authority := &eventAuthority{binding: c.selection.Binding}
	c.recheck = authority.Recheck
	return func(epoch uint64, turn string) (capability.HandoffTurn, *taskrepo.Route) {
		t.Helper()
		route, err := owner.Select(task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task-exact", TaskEpoch: epoch, ParticipantID: "participant", TurnID: turn})
		if err != nil {
			t.Fatal(err)
		}
		service, err := turns(t).Build(route, c, authority, true)
		if err != nil {
			t.Fatal(err)
		}
		return service, route
	}
}

func journaledCreate(c *Client) capability.HandoffEffect {
	b := c.selection.Binding
	return capability.HandoffEffect{Action: task.Create, OperationID: "create", TaskID: "task-exact", Message: "bounded fixture", Selection: task.Selection{Provider: b.Provider, ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}}
}

// turns is what composition hands the lifetime.
func turns(t *testing.T) *turn.Capability {
	t.Helper()
	made, err := turn.New(intent.Fingerprint, providerevents.NewProgress, budget.New(time.Now, context.WithDeadline))
	if err != nil {
		t.Fatal(err)
	}
	return made
}

// A refusal before the write ran nothing and settles the operation: left
// unsettled, it fences the task and a turn that just ended is never shown.
func TestSourceOnlyRefusalBeforeWriteSettlesInJournal(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Message, task.Continue, task.Cancel} {
		t.Run(string(action), func(t *testing.T) {
			c, f := newFixture(t)
			c.followup, c.interrupt = followupQualification(c.selection), interruptQualification(c.selection)
			status := "inProgress"
			f.handle = func(q fixtureRequest) (any, bool) {
				v, drop := f.response(q)
				if q.method == "thread/turns/list" {
					v.(map[string]any)["data"].([]any)[0].(map[string]any)["status"] = status
				}
				return v, drop
			}
			open := journaledTask(t, c)
			service, route := open(1, "farol-turn")
			ctx := context.Background()
			if action == task.Create {
				for n := range maxOperations {
					c.used[strconv.Itoa(n)] = [32]byte{}
				}
			}
			created, err := service.Apply(ctx, journaledCreate(c))
			if err != nil {
				t.Fatal(err)
			}
			receipt, code, mutations := created, "CODEX_OPERATION_CAPACITY", 0
			ended := task.Refused
			if action != task.Create {
				if receipt.State != task.Known {
					t.Fatal(receipt)
				}
				mutations, ended, status = 2, task.Completed, "completed"
			}
			switch action {
			case task.Message:
				// The turn ended just before the message.
				sent, err := service.Apply(ctx, capability.HandoffEffect{Action: task.Message, OperationID: "steer", TaskID: "task-exact", Message: "bounded steer", DispatchID: "create"})
				if err != nil {
					t.Fatal(err)
				}
				receipt, code = sent, "CODEX_ACTIVE_TURN_REQUIRED"
			case task.Cancel:
				stopped, err := service.Apply(ctx, capability.HandoffEffect{Action: task.Cancel, OperationID: "stop", TaskID: "task-exact", DispatchID: "create", Expected: completeRef()})
				if err != nil {
					t.Fatal(err)
				}
				receipt, code = stopped, "CODEX_ACTIVE_TURN_REQUIRED"
			case task.Continue:
				if seen, err := observed(ctx, route, c, "task-exact"); err != nil || seen.Lifecycle != task.Completed {
					t.Fatal(seen, err)
				}
				status = "inProgress"
				service, route = open(2, "follow-turn")
				sent, err := service.Apply(ctx, capability.HandoffEffect{Action: task.Continue, OperationID: "follow", TaskID: "task-exact", Message: "bounded follow-up", DispatchID: "create"})
				if err != nil {
					t.Fatal(err)
				}
				receipt, code = sent, "CODEX_COMPLETED_PARENT_REQUIRED"
				status = "completed"
			}
			if receipt != (task.Receipt{State: task.Rejected, Code: code}) {
				t.Fatalf("refusal did not settle: %+v", receipt)
			}
			snapshot, err := route.Read(ctx, "task-exact")
			if err != nil || snapshot.Pending != "" {
				t.Fatal("refused operation left pending", snapshot, err)
			}
			seen, err := observed(ctx, route, c, "task-exact")
			if err != nil || seen.Lifecycle != ended {
				t.Fatal("end of the task hidden", seen, err)
			}
			if len(f.seen("thread/start"))+len(f.seen("turn/start"))+len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != mutations {
				t.Fatal("refused operation reached the provider")
			}
		})
	}
}

func TestSourceOnlyHandoffUsesTheExactReadOnlySandbox(t *testing.T) {
	for _, mode := range []string{"ready", "unqualified", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newFixture(t)
			c.selection.Sandbox, c.selection.ApprovalPolicy = "read-only", "on-request"
			f.selection = c.selection
			f.valid.Store(mode != "unqualified")
			f.launchError = mode == "unavailable"
			c.message = messageQualification(c.selection)
			d := dispatch(c.selection, "create-once")
			d.Intent.Parent = task.Parent{}
			d.Intent.Admission = task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: d.Intent.TaskID, TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"}
			r, err := c.Create(context.Background(), d, func(task.Reference) error { return nil })
			threads, turns := f.seen("thread/start"), f.seen("turn/start")
			if mode != "ready" {
				if err != nil || r.State != task.Rejected || len(threads)+len(turns) != 0 || f.launches.Load() > 1 {
					t.Fatal(r, err, f.launches.Load())
				}
				return
			}
			if err != nil || r.State != task.Known || len(threads) != 1 || len(turns) != 1 || f.launches.Load() != 1 {
				t.Fatal(r, err, len(threads), len(turns))
			}
			thread, turn := threads[0].params, turns[0].params
			policy, ok := object(turn, "sandboxPolicy")
			network, explicit := boolean(policy, "networkAccess")
			if !equals(thread, "sandbox", "read-only") || !equals(thread, "approvalPolicy", "on-request") ||
				!equals(turn, "approvalPolicy", "on-request") || !equals(turn, "clientUserMessageId", d.Intent.OperationID) ||
				!ok || !equals(policy, "type", "readOnly") || !explicit || network || len(policy) != 2 {
				t.Fatal("read-only handoff changed its execution limits")
			}
		})
	}
}

func TestRestrictedSelectionDoesNotLaunch(t *testing.T) {
	for _, sandbox := range []string{"read-only", "workspace-write"} {
		c, f := newFixture(t)
		c.selection.FullShell, c.selection.Sandbox = false, sandbox
		f.selection = c.selection
		c.followup = followupQualification(c.selection)
		c.message = messageQualification(c.selection)
		ctx := context.Background()
		if caps, err := c.Supports(ctx, c.selection.Binding); err != task.ErrUnsupported || caps != (task.Capabilities{}) {
			t.Fatal(caps, err)
		}
		create := dispatch(c.selection, "create")
		follow := followupDispatch(c.selection, "continue")
		message := followupDispatch(c.selection, "steer")
		message.Intent.Action = task.Message
		for _, request := range []client.Dispatch{create, follow, message} {
			r, _ := c.Dispatch(ctx, request, func(task.Reference) error { t.Fatal("unexpected progress"); return nil })
			if r.State != task.Rejected || r.Code != "TASK_CONTROL_NOT_QUALIFIED" || f.launches.Load() != 0 || f.checks.Load() != 0 {
				t.Fatal(sandbox, request.Intent.Action, r, f.launches.Load(), f.checks.Load())
			}
		}
	}
}

// observed stores what the provider says of a task's turn and returns the task.
func observed(ctx context.Context, journal interface {
	Read(context.Context, string) (*repo.Snapshot, error)
	Observe(context.Context, repo.Snapshot, task.Task) error
}, provider interface {
	Observe(context.Context, task.Binding, task.Reference) (client.Observation, error)
}, id string) (task.Task, error) {
	before, err := journal.Read(ctx, id)
	if err != nil {
		return task.Task{}, err
	}
	current := before.Task
	if !current.CanObserve(before.Pending) {
		return current, nil
	}
	seen, err := provider.Observe(ctx, current.Binding, current.Reference)
	if err != nil {
		return task.Task{}, err
	}
	next, err := current.Observe(seen.Reference, seen.Lifecycle, seen.Result)
	if err != nil {
		return task.Task{}, err
	}
	return next, journal.Observe(ctx, *before, next)
}
