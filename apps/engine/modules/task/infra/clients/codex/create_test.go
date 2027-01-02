package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/fields"
	"github.com/legrch/farol/tests/support/frame"
)

func TestSourceOnlySelectedCreateAndObserve(t *testing.T) {
	c, f := newFixture(t)
	if f.checks.Load() != 0 || f.launches.Load() != 0 {
		t.Fatal("constructor performed host operations")
	}
	caps, err := c.Supports(context.Background(), c.selection.Binding)
	if err != nil || caps != (task.Capabilities{
		Create:  true,
		Message: true,
	}) {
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
	if !fields.Equals(start, "projectId", c.selection.Binding.ProjectID) || !fields.Equals(start, "cwd", c.selection.Binding.Writer.Path) || !fields.Equals(start, "model", c.selection.Binding.Model) {
		t.Fatal("thread route not exact")
	}
	if fallback, ok := fields.Bool(start, "allowProviderModelFallback"); !ok || fallback {
		t.Fatal("model fallback enabled")
	}
	if ephemeral, ok := fields.Bool(start, "ephemeral"); !ok || ephemeral {
		t.Fatal("persistent thread not requested")
	}
	policy, ok := fields.Object(turn, "sandboxPolicy")
	network, haveNetwork := fields.Bool(policy, "networkAccess")
	roots, haveRoots := fields.Array(policy, "writableRoots", 1)
	if !fields.Equals(turn, "threadId", "thread-exact") || !fields.Equals(turn, "effort", "high") || !ok || !haveNetwork || network || !haveRoots || string(roots[0]) != `"/fixture/writer"` {
		t.Fatal("turn policy not exact")
	}
	o, err := c.Observe(context.Background(), clientport.ObserveParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	})
	if err != nil || o.Reference != completeRef() || o.Lifecycle != task.Completed || o.Result != "source-only final" {
		t.Fatalf("observe: %+v %v", o, err)
	}
	if f.launches.Load() != 1 {
		t.Fatal("observation reconnected")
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
					return domain.ErrIdentity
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
		raw, _ := json.Marshal(map[string]any{
			"id": q.id,
			"error": map[string]any{
				"code":    -32603,
				"message": "synthetic source-only error",
			},
		})
		if err := frame.Send(conn, 1, raw); err != nil {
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
			d.Intent.Admission = task.AdmissionBinding{
				OwnerID:       "owner",
				SessionID:     "session",
				TaskID:        d.Intent.TaskID,
				TaskEpoch:     1,
				ParticipantID: "participant",
				TurnID:        "turn",
			}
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
			policy, ok := fields.Object(turn, "sandboxPolicy")
			network, explicit := fields.Bool(policy, "networkAccess")
			if !fields.Equals(thread, "sandbox", "read-only") || !fields.Equals(thread, "approvalPolicy", "on-request") ||
				!fields.Equals(turn, "approvalPolicy", "on-request") || !fields.Equals(turn, "clientUserMessageId", d.Intent.OperationID) ||
				!ok || !fields.Equals(policy, "type", "readOnly") || !explicit || network || len(policy) != 2 {
				t.Fatal("read-only handoff changed its execution limits")
			}
		})
	}
}

func TestSourceOnlyWebSocketPostEffectReadFailureNeverResends(t *testing.T) {
	for name, raw := range map[string][]byte{
		"noncanonical-16": {0x81, 126, 0, 125},
		"truncated-64":    {0x81, 127, 0, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := newFixture(t)
			f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
				if q.method != "turn/start" {
					return nil
				}
				if err := frame.WriteAll(conn, raw); err != nil {
					return err
				}
				return errors.New("source-only post-effect reply failure")
			}
			d := dispatch(c.selection, "post-effect-frame-failure")
			r, err := c.Create(context.Background(), d, func(task.Reference) error { return nil })
			if err != nil || r.State != task.Uncertain || r.Reference != (task.Reference{ThreadID: "thread-exact"}) {
				t.Fatalf("failed acknowledgement misclassified: %+v %v", r, err)
			}
			for _, id := range []string{"post-effect-frame-failure", "other-after-frame-failure"} {
				again, err := c.Create(context.Background(), dispatch(c.selection, id), func(task.Reference) error { t.Fatal("late effect callback"); return nil })
				if err != nil || again.State != task.Uncertain {
					t.Fatalf("read failure enabled dispatch: %+v %v", again, err)
				}
			}
			if _, err := c.Supports(context.Background(), c.selection.Binding); !errors.Is(err, domain.ErrUnavailable) {
				t.Fatal("connection failure did not fence capability", err)
			}
			if _, err := c.Observe(context.Background(), clientport.ObserveParams{
				Binding: c.selection.Binding,
				At:      completeRef(),
			}); !errors.Is(err, domain.ErrUnknown) {
				t.Fatal("connection failure produced observation", err)
			}
			if f.launches.Load() != 1 || len(f.seen("thread/start")) != 1 || len(f.seen("turn/start")) != 1 || len(f.seen("thread/read")) != 0 {
				t.Fatal("post-effect read failure reopened a proxy or sent another effect")
			}
		})
	}
}
