package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/websocket"
	"github.com/legrch/farol/tests/support/frame"
)

func TestSourceOnlyLostMutationAcknowledgementIsSticky(t *testing.T) {
	for _, method := range []string{"thread/start", "turn/start"} {
		t.Run(method, func(t *testing.T) {
			c, f := newFixture(t)
			f.handle = func(r fixtureRequest) (any, bool) {
				if r.method == method {
					return nil, true
				}
				return f.response(r)
			}
			var refs []task.Reference
			d := dispatch(c.selection, "lost-ack")
			r, err := c.Create(context.Background(), d, func(ref task.Reference) error { refs = append(refs, ref); return nil })
			if err != nil || r.State != task.Uncertain {
				t.Fatalf("lost ACK: %+v %v", r, err)
			}
			if method == "thread/start" && (len(refs) != 0 || r.Reference != (task.Reference{})) {
				t.Fatal("invented lost thread lineage")
			}
			if method == "turn/start" && (len(refs) != 1 || r.Reference != (task.Reference{ThreadID: "thread-exact"})) {
				t.Fatal("lost retained thread lineage")
			}
			for _, id := range []string{"lost-ack", "different-operation"} {
				again, _ := c.Create(context.Background(), dispatch(c.selection, id), func(task.Reference) error { t.Fatal("late callback"); return nil })
				if again.State != task.Uncertain {
					t.Fatalf("replay: %+v", again)
				}
			}
			if _, err := c.Supports(context.Background(), c.selection.Binding); !errors.Is(err, domain.ErrUnavailable) {
				t.Fatal("uncertainty did not fence capabilities")
			}
			if _, err := c.Observe(context.Background(), clientport.ObserveParams{
				Binding: c.selection.Binding,
				At:      completeRef(),
			}); err == nil {
				t.Fatal("lost connection observed success")
			}
			if f.launches.Load() != 1 || len(f.seen(method)) != 1 {
				t.Fatal("mutation/proxy repeated")
			}
		})
	}
}
func TestSourceOnlyCallbackFailureStopsMutation(t *testing.T) {
	for _, at := range []int{1, 2} {
		t.Run(string(rune('0'+at)), func(t *testing.T) {
			c, f := newFixture(t)
			calls := 0
			r, _ := c.Create(context.Background(), dispatch(c.selection, "callback-fails"), func(task.Reference) error {
				calls++
				if calls == at {
					return domain.ErrUnknown
				}
				return nil
			})
			if r.State != task.Uncertain || calls != at {
				t.Fatalf("callback failure: %+v calls %d", r, calls)
			}
			if at == 1 && (r.Reference.TurnID != "" || len(f.seen("turn/start")) != 0) {
				t.Fatal("turn sent after failed thread persistence")
			}
			if at == 2 && r.Reference != completeRef() {
				t.Fatal("complete uncertain lineage lost")
			}
			later, _ := c.Create(context.Background(), dispatch(c.selection, "new-after-callback"), func(task.Reference) error { return nil })
			if later.State != task.Uncertain || len(f.seen("thread/start")) != 1 {
				t.Fatal("callback fence bypassed")
			}
		})
	}
}
func TestSourceOnlyQualificationFailuresHaveNoMutation(t *testing.T) {
	for _, mode := range []string{"physical", "grant", "expired", "launch", "upgrade", "initialize-home", "model", "effort", "default-missing", "project", "ambiguous-project", "wrong-binding", "omitted-effective-effort"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newFixture(t)
			d := dispatch(c.selection, "qualification")
			switch mode {
			case "physical":
				f.valid.Store(false)
			case "grant":
				c.recheck = func(context.Context, task.Binding) error { return domain.ErrIdentity }
			case "expired":
				c.now = func() time.Time { return c.selection.ExpiresAt }
			case "launch":
				f.launchError = true
			case "upgrade":
				f.badHandshake = true
			case "wrong-binding":
				d.Intent.Binding.HostID = "other-host"
			case "omitted-effective-effort":
				c.selection.Binding.Effort = ""
				f.selection = c.selection
				d.Intent.Binding = c.selection.Binding
			}
			f.handle = func(q fixtureRequest) (any, bool) {
				v, drop := f.response(q)
				m, _ := v.(map[string]any)
				if mode == "initialize-home" && q.method == "initialize" {
					m["codexHome"] = "/other/home"
				}
				if q.method == "model/list" {
					rows := m["data"].([]any)
					row := rows[0].(map[string]any)
					switch mode {
					case "model":
						row["model"] = "other-model"
					case "effort":
						row["supportedReasoningEfforts"] = []any{}
						row["defaultReasoningEffort"] = nil
					case "default-missing":
						delete(row, "defaultReasoningEffort")
					}
				}
				if q.method == "project/list" {
					switch mode {
					case "project":
						m["data"] = []any{}
					case "ambiguous-project":
						m["data"] = append(m["data"].([]any), map[string]any{
							"id":    "other-project",
							"roots": []any{map[string]any{"path": c.selection.Binding.Project.Path}},
						})
					}
				}
				return v, drop
			}
			r, _ := c.Create(context.Background(), d, func(task.Reference) error { t.Fatal("unqualified lineage"); return nil })
			if r.State != task.Rejected || len(f.seen("thread/start")) != 0 || len(f.seen("turn/start")) != 0 {
				t.Fatalf("qualification: %+v", r)
			}
		})
	}
}
func TestSourceOnlyMalformedMutationReplyFences(t *testing.T) {
	for _, mode := range []string{"thread-model", "thread-root", "thread-project", "sandbox", "turn-id", "response-id", "duplicate-key"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newFixture(t)
			if mode == "response-id" {
				f.badID = "thread/start"
			}
			f.handle = func(q fixtureRequest) (any, bool) {
				v, drop := f.response(q)
				m, _ := v.(map[string]any)
				if q.method == "thread/start" {
					switch mode {
					case "thread-model":
						m["model"] = "other"
					case "thread-root":
						m["cwd"] = "/other/writer"
					case "thread-project":
						m["thread"].(map[string]any)["projectId"] = "other"
					case "sandbox":
						m["sandbox"] = map[string]any{"type": "dangerFullAccess"}
					case "duplicate-key":
						return json.RawMessage(`{"thread":{"id":"one","id":"two"}}`), false
					}
				}
				if q.method == "turn/start" && mode == "turn-id" {
					m["turn"] = map[string]any{"id": ""}
				}
				return v, drop
			}
			r, _ := c.Create(context.Background(), dispatch(c.selection, "malformed"), func(task.Reference) error { return nil })
			if r.State != task.Uncertain {
				t.Fatalf("malformed mutation: %+v", r)
			}
			again, _ := c.Create(context.Background(), dispatch(c.selection, "after-malformed"), func(task.Reference) error { return nil })
			if again.State != task.Uncertain || len(f.seen("thread/start")) != 1 {
				t.Fatal("malformed reply authorized a second effect")
			}
		})
	}
}

// CPU-only account notifications over net.Pipe, with current Binding/Parent
// and immutable dispatch hook. No real account, host or provider is inspected.
func epochNotice(peer net.Conn, connection *proxy, method string) error {
	before := connection.epoch.Load()
	raw, err := json.Marshal(map[string]any{
		"method": method,
		"params": map[string]any{},
	})
	if err != nil {
		return err
	}
	if err := frame.Send(peer, 1, raw); err != nil {
		return err
	}
	deadline := time.Now().Add(time.Second)
	for connection.epoch.Load() == before {
		if connection.lost.Load() || time.Now().After(deadline) {
			return fmt.Errorf("CPU notification was not consumed")
		}
		runtime.Gosched()
	}
	return nil
}

func TestDispatchEpochChangesBeforePhysicalWrite(t *testing.T) {
	for _, notification := range []string{"account/updated", "account/login/completed"} {
		for _, followup := range []bool{false, true} {
			for _, observed := range []bool{false, true} {
				windows := []string{"queued-before", "hook-before"}
				if !followup {
					windows = append(windows, "queued-between", "hook-between")
				}
				for _, window := range windows {
					t.Run(notification+"/"+testGuardName(followup, observed)+"/"+window, func(t *testing.T) {
						var c *Client
						var peer net.Conn
						var hookCalls atomic.Int32
						var expected task.Intent
						between := strings.HasSuffix(window, "between")
						targetHook := int32(1)
						if between {
							targetHook = 2
						}
						var f *pipeFixture
						c, f, _ = newGuardFixture(t, followup, func(_ context.Context, got task.Intent) error {
							if !reflect.DeepEqual(got, expected) {
								return domain.ErrIdentity
							}
							if hookCalls.Add(1) == targetHook && strings.HasPrefix(window, "hook") {
								// Test peer injects the notification while the simulated
								// Root hook is awaiting. There is no Chat gate or native IO.
								if err := epochNotice(peer, c.connection, notification); err != nil {
									t.Error(err)
									return domain.ErrUnknown
								}
							}
							return nil // Binding and original Parent remain current.
						})
						ready := make(chan net.Conn, 1)
						var capture sync.Once
						f.beforeReply = func(_ fixtureRequest, connection net.Conn, _ *bufio.Reader) error {
							capture.Do(func() { ready <- connection })
							return nil
						}
						if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil {
							t.Fatal(err)
						}
						peer = <-ready
						original := c.connection
						qualifiedEpoch := original.epoch.Load()
						d := guardDispatch(c, followup, "epoch-window")
						expected = d.Intent
						var refs []task.Reference
						locked := make(chan heldSend, 1)
						if window == "queued-before" {
							method := "project/list"
							if followup {
								method = "thread/turns/list"
							}
							var armed atomic.Bool
							f.beforeReply = func(q fixtureRequest, _ net.Conn, _ *bufio.Reader) error {
								if q.method == method && armed.CompareAndSwap(false, true) {
									var id uint64
									if err := json.Unmarshal(q.id, &id); err != nil {
										return err
									}
									locked <- heldSend{
										prior:   id,
										release: holdWrites(original.ws),
									}
								}
								return nil
							}
						}
						progress := func(ref task.Reference) error {
							refs = append(refs, ref)
							if window == "queued-between" {
								release := holdWrites(original.ws)
								original.mu.Lock()
								prior := original.nextID - 1
								original.mu.Unlock()
								locked <- heldSend{
									prior:   prior,
									release: release,
								}
							}
							return nil
						}
						type answer struct {
							receipt task.Receipt
							err     error
						}
						done := make(chan answer, 1)
						callCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
						defer cancel()
						go func() { r, err := guardInvoke(c, callCtx, observed, d, progress); done <- answer{r, err} }()
						if strings.HasPrefix(window, "queued") {
							var held heldSend
							select {
							case held = <-locked:
							case <-time.After(time.Second):
								t.Fatal("mutation did not hold send lock")
							}
							defer held.release()
							deadline := time.Now().Add(time.Second)
							for {
								original.mu.Lock()
								queued := original.pending != nil && original.pendingID > held.prior
								original.mu.Unlock()
								if queued {
									break
								}
								if time.Now().After(deadline) {
									t.Fatal("mutation was not queued behind send lock")
								}
								runtime.Gosched()
							}
							if err := epochNotice(peer, original, notification); err != nil {
								t.Fatal(err)
							}
							held.release()
						}
						var out answer
						select {
						case out = <-done:
						case <-time.After(2 * time.Second):
							t.Fatal("mutation did not finish")
						}
						wantThreads := 0
						wantRef := task.Reference{}
						if between {
							wantThreads = 1
							wantRef.ThreadID = "thread-exact"
						}
						if followup {
							wantRef = d.Intent.Expected
						}
						if out.err != nil || out.receipt.State != task.Uncertain || len(f.seen("thread/start")) != wantThreads || len(f.seen("turn/start")) != 0 {
							t.Fatalf("new Send followed %s in %s: thread=%d turn=%d receipt=%+v err=%v", notification, window, len(f.seen("thread/start")), len(f.seen("turn/start")), out.receipt, out.err)
						}
						if out.receipt.Reference != wantRef {
							t.Fatal("wrong retained lineage", out.receipt, wantRef)
						}
						if between && !reflect.DeepEqual(refs, []task.Reference{{ThreadID: "thread-exact"}}) {
							t.Fatal("partial lineage was lost or new turn published", refs)
						}
						if !between && len(refs) != 0 {
							t.Fatal("unstarted operation published lineage", refs)
						}
						if c.connection != original || original.epoch.Load() != qualifiedEpoch+1 || f.launches.Load() != 1 {
							t.Fatal("epoch drift replaced or requalified the connection")
						}
						requireGuardNoRetry(t, c, f, followup, observed, d)
					})
				}
			}
		}
	}
}

// CPU-only net.Pipe policy vectors; no native/provider qualification.
func newGuardFixture(t *testing.T, followup bool, check func(context.Context, task.Intent) error) (*Client, *pipeFixture, Options) {
	t.Helper()
	s := testSelection()
	f := &pipeFixture{selection: s}
	f.valid.Store(true)
	o := Options{
		Selection:       s,
		Boundary:        f,
		Now:             func() time.Time { return s.GrantedAt.Add(time.Minute) },
		Recheck:         func(context.Context, task.Binding) error { return nil },
		RecheckDispatch: check,
	}
	if followup {
		o.Followup = followupQualification(s)
		f.handle = func(q fixtureRequest) (any, bool) { return followupResponse(f, q) }
	}
	c, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c, f, o
}
func guardDispatch(c *Client, followup bool, id string) clientport.Dispatch {
	if followup {
		return followupDispatch(c.selection, id)
	}
	return dispatch(c.selection, id)
}
func guardInvoke(c *Client, ctx context.Context, observed bool, d clientport.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	if observed {
		return c.DispatchObserved(ctx, clientport.DispatchObservedParams{
			Dispatch: d,
			Progress: progress,
			Record:   func(context.Context, task.ExecutionEvent) error { return nil },
		})
	}
	return c.Dispatch(ctx, d, progress)
}
func requireGuardNoRetry(t *testing.T, c *Client, f *pipeFixture, followup, observed bool, original clientport.Dispatch) {
	t.Helper()
	threads, turns, launches := len(f.seen("thread/start")), len(f.seen("turn/start")), f.launches.Load()
	for _, d := range []clientport.Dispatch{original, guardDispatch(c, followup, "different-operation")} {
		r, err := guardInvoke(c, context.Background(), observed, d, func(task.Reference) error { return nil })
		if err != nil || r.State != task.Uncertain || len(f.seen("thread/start")) != threads || len(f.seen("turn/start")) != turns || f.launches.Load() != launches {
			t.Fatal("guard refusal became another effect/connection", r, err)
		}
	}
}

func TestDispatchGuardQualificationWithdrawal(t *testing.T) {
	for _, followup := range []bool{false, true} {
		for _, observed := range []bool{false, true} {
			windows := []string{"model/list", "project/list"}
			if followup {
				windows = append(windows, "thread/read", "thread/turns/list")
			} else {
				windows = append(windows, "between-starts")
			}
			for _, window := range windows {
				t.Run(testGuardName(followup, observed)+"/"+window, func(t *testing.T) {
					var withdrawn atomic.Bool
					var checked atomic.Int32
					var expected task.Intent
					c, f, _ := newGuardFixture(t, followup, func(_ context.Context, got task.Intent) error {
						checked.Add(1)
						if !reflect.DeepEqual(got, expected) {
							return domain.ErrIdentity
						}
						if withdrawn.Load() {
							return domain.ErrState
						}
						return nil
					})
					// Supports has no dispatch intent. It may check the presence of the
					// immutable hook, but must not invoke it or invent an intention.
					if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil {
						t.Fatal(err)
					}
					if checked.Load() != 0 {
						t.Fatal("Supports fabricated dispatch authority")
					}
					f.handle = func(q fixtureRequest) (any, bool) {
						if q.method == window {
							withdrawn.Store(true)
						}
						if followup {
							return followupResponse(f, q)
						}
						return f.response(q)
					}
					d := guardDispatch(c, followup, "parent-window")
					expected = d.Intent
					var refs []task.Reference
					r, err := guardInvoke(c, context.Background(), observed, d, func(ref task.Reference) error {
						refs = append(refs, ref)
						if window == "between-starts" {
							withdrawn.Store(true)
						}
						return nil
					})
					wantThreads := 0
					if window == "between-starts" {
						wantThreads = 1
					}
					if err != nil || r.State != task.Uncertain || len(f.seen("thread/start")) != wantThreads || len(f.seen("turn/start")) != 0 || checked.Load() == 0 {
						t.Fatalf("withdrawal %s leaked Send: receipt=%+v err=%v thread=%d turn=%d checks=%d", window, r, err, len(f.seen("thread/start")), len(f.seen("turn/start")), checked.Load())
					}
					if wantThreads == 1 && (r.Reference != (task.Reference{ThreadID: "thread-exact"}) || !reflect.DeepEqual(refs, []task.Reference{{ThreadID: "thread-exact"}})) {
						t.Fatal("lost partial thread lineage", r, refs)
					}
					if followup && r.Reference != d.Intent.Expected {
						t.Fatal("lost exact original vendor parent", r)
					}
					requireGuardNoRetry(t, c, f, followup, observed, d)
				})
			}
		}
	}
}
func testGuardName(followup, observed bool) string {
	name := "create"
	if followup {
		name = "continue"
	}
	if observed {
		name += "/observed"
	} else {
		name += "/plain"
	}
	return name
}

func TestDispatchGuardWithdrawalWhileWriteLockHeld(t *testing.T) {
	for _, followup := range []bool{false, true} {
		for _, observed := range []bool{false, true} {
			t.Run(testGuardName(followup, observed), func(t *testing.T) {
				var withdrawn atomic.Bool
				var checks atomic.Int32
				c, f, _ := newGuardFixture(t, followup, func(context.Context, task.Intent) error {
					checks.Add(1)
					if withdrawn.Load() {
						return domain.ErrState
					}
					return nil
				})
				if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil {
					t.Fatal(err)
				}
				locked := make(chan heldSend, 1)
				window := "project/list"
				if followup {
					window = "thread/turns/list"
				}
				var armed atomic.Bool
				f.beforeReply = func(q fixtureRequest, _ net.Conn, _ *bufio.Reader) error {
					if q.method == window && armed.CompareAndSwap(false, true) {
						var id uint64
						if err := json.Unmarshal(q.id, &id); err != nil {
							return err
						}
						locked <- heldSend{
							prior:   id,
							release: holdWrites(c.connection.ws),
						}
					}
					return nil
				}
				d := guardDispatch(c, followup, "lock-window")
				type answer struct {
					receipt task.Receipt
					err     error
				}
				done := make(chan answer, 1)
				callCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				go func() {
					r, err := guardInvoke(c, callCtx, observed, d, func(task.Reference) error { return nil })
					done <- answer{r, err}
				}()
				var held heldSend
				select {
				case held = <-locked:
				case <-time.After(time.Second):
					t.Fatal("qualification did not hold write lock")
				}
				defer held.release()
				// The next RPC is registered, and its writer is queued behind
				// the held transport mutex. No timed guess at qualification.
				deadline := time.Now().Add(time.Second)
				for {
					c.connection.mu.Lock()
					queued := c.connection.pending != nil && c.connection.pendingID > held.prior
					c.connection.mu.Unlock()
					if queued {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("mutation did not reach send queue")
					}
					runtime.Gosched()
				}
				if checks.Load() != 0 {
					t.Fatal("dispatch hook ran before send-lock acquisition")
				}
				withdrawn.Store(true)
				held.release()
				var out answer
				select {
				case out = <-done:
				case <-time.After(time.Second):
					t.Fatal("guarded send did not finish")
				}
				if out.err != nil || out.receipt.State != task.Uncertain || len(f.seen("thread/start")) != 0 || len(f.seen("turn/start")) != 0 || checks.Load() != 1 {
					t.Fatal("parent withdrawal while queued leaked physical write", out, checks.Load())
				}
				requireGuardNoRetry(t, c, f, followup, observed, d)
			})
		}
	}
}

// Farol knows that a start it kept back was never sent, and says so of a task
// without a Chat. From the first byte on nothing is known.
func TestAHandedOffStartThatWasKeptBackIsRefused(t *testing.T) {
	for _, followup := range []bool{false, true} {
		for _, observed := range []bool{false, true} {
			for _, mode := range []string{"withdrawn", "withdrawn after the thread", "disconnected", "cancelled", "answer lost"} {
				t.Run(testGuardName(followup, observed)+"/"+mode, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					var c *Client
					var checks atomic.Int32
					c, f, _ := newGuardFixture(t, followup, func(context.Context, task.Intent) error {
						check := checks.Add(1)
						switch {
						case mode == "withdrawn", mode == "withdrawn after the thread" && check == 2:
							return domain.ErrState
						case mode == "disconnected":
							c.connection.fail()
						case mode == "cancelled":
							cancel()
						}
						return nil
					})
					c.message = messageQualification(c.selection)
					respond := f.handle
					if respond == nil {
						respond = f.response
					}
					f.handle = func(q fixtureRequest) (any, bool) {
						if q.method == "turn/start" && mode == "answer lost" {
							return nil, true
						}
						return respond(q)
					}
					c.message = messageQualification(c.selection)
					d := guardDispatch(c, followup, "kept-back")
					d.Intent.Parent = task.Parent{}
					d.Intent.Admission = task.AdmissionBinding{
						OwnerID:       "owner",
						SessionID:     "session",
						TaskID:        d.Intent.TaskID,
						TaskEpoch:     2,
						ParticipantID: "participant",
						TurnID:        "turn",
					}
					r, err := guardInvoke(c, ctx, observed, d, func(task.Reference) error { return nil })
					threads, turns, want := 0, 0, refused(task.NotSent)
					if !followup && (mode == "withdrawn after the thread" || mode == "answer lost") {
						threads = 1
					}
					if mode == "answer lost" {
						turns, want = 1, unknown(task.Reference{ThreadID: "thread-exact"})
						if followup {
							want = unknown(d.Intent.Expected)
						}
					}
					if err != nil || r != want || len(f.seen("thread/start")) != threads || len(f.seen("turn/start")) != turns {
						t.Fatal(r, err, len(f.seen("thread/start")), len(f.seen("turn/start")))
					}
					requireGuardNoRetry(t, c, f, followup, observed, d)
				})
			}
		}
	}
}

// The same of a control of a running turn.
func TestAHandedOffControlThatWasKeptBackIsRefused(t *testing.T) {
	for _, method := range []string{"turn/steer", "turn/interrupt"} {
		for _, cause := range []string{"withdrawn", "connection lost", "time out", "answer lost"} {
			t.Run(method+"/"+cause, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c, f := newMessageFixture(t)
				d, noRetry := messageDispatch(c.selection, "kept-back"), requireNoMessageRetry
				if method == "turn/interrupt" {
					c, f = newCancelFixture(t)
					d, noRetry = cancelDispatch(c.selection, "kept-back"), requireNoCancelRetry
				}
				d.Intent.Parent = task.Parent{}
				c.dispatchRecheck = func(context.Context, task.Intent) error {
					switch cause {
					case "withdrawn":
						return domain.ErrState
					case "connection lost":
						c.connection.fail()
					case "time out":
						cancel()
					}
					return nil
				}
				respond := f.handle
				f.handle = func(q fixtureRequest) (any, bool) {
					if q.method == method && cause == "answer lost" {
						return nil, true
					}
					return respond(q)
				}
				r, err := c.Dispatch(ctx, d, func(task.Reference) error { return nil })
				sent, want := 0, refused(task.NotSent)
				if cause == "answer lost" {
					sent, want = 1, unknown(d.Intent.Expected)
				}
				if err != nil || r != want || len(f.seen(method)) != sent {
					t.Fatal(r, err, len(f.seen(method)))
				}
				noRetry(t, c, f, d)
			})
		}
	}
}

// The thread is there and the turn was not asked for: whatever changed between the
// two, there is no worker.
func TestAHandedOffCreateThatStopsAtItsThreadIsRefused(t *testing.T) {
	for _, observed := range []bool{false, true} {
		for _, cause := range []string{"grant renewed", "account changed", "time out", "connection lost"} {
			t.Run(testGuardName(false, observed)+"/"+cause, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c, f, _ := newGuardFixture(t, false, func(context.Context, task.Intent) error { return nil })
				c.message = messageQualification(c.selection)
				var renewed atomic.Bool
				c.recheck = func(context.Context, task.Binding) error {
					if renewed.Load() {
						return domain.ErrIdentity
					}
					return nil
				}
				d := dispatch(c.selection, "thread-only")
				d.Intent.Parent = task.Parent{}
				d.Intent.Admission = task.AdmissionBinding{
					OwnerID:       "owner",
					SessionID:     "session",
					TaskID:        d.Intent.TaskID,
					TaskEpoch:     1,
					ParticipantID: "participant",
					TurnID:        "turn",
				}
				var refs []task.Reference
				r, err := guardInvoke(c, ctx, observed, d, func(ref task.Reference) error {
					refs = append(refs, ref)
					switch cause {
					case "grant renewed":
						renewed.Store(true)
					case "account changed":
						c.connection.epoch.Add(1)
					case "time out":
						cancel()
					case "connection lost":
						c.connection.fail()
					}
					return nil
				})
				if err != nil || r != refused(task.NotSent) || !reflect.DeepEqual(refs, []task.Reference{{ThreadID: "thread-exact"}}) || len(f.seen("thread/start")) != 1 || len(f.seen("turn/start")) != 0 {
					t.Fatal(r, err, refs)
				}
				renewed.Store(false)
				requireGuardNoRetry(t, c, f, false, observed, d)
			})
		}
	}
}

func TestDispatchGuardErrorAndCancellation(t *testing.T) {
	for _, followup := range []bool{false, true} {
		for _, mode := range []string{"error", "panic", "cancel-error", "cancel-nil"} {
			t.Run(testGuardName(followup, false)+"/"+mode, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c, f, _ := newGuardFixture(t, followup, func(context.Context, task.Intent) error {
					if mode == "error" {
						return errors.New("private guard diagnostic")
					}
					if mode == "panic" {
						panic("private guard panic")
					}
					cancel()
					if mode == "cancel-error" {
						return context.Canceled
					}
					return nil
				})
				d := guardDispatch(c, followup, "refused-guard")
				r, err := c.Dispatch(ctx, d, func(task.Reference) error { return nil })
				if err != nil || r.State != task.Uncertain || len(f.seen("thread/start")) != 0 || len(f.seen("turn/start")) != 0 {
					t.Fatal("guard error/cancel reached first Send", r, err)
				}
				requireGuardNoRetry(t, c, f, followup, false, d)
			})
		}
	}
}
func TestDispatchGuardMissingKeepsOnlyReads(t *testing.T) {
	for _, followup := range []bool{false, true} {
		t.Run(testGuardName(followup, false), func(t *testing.T) {
			c, f, _ := newGuardFixture(t, followup, nil)
			caps, err := c.Supports(context.Background(), c.selection.Binding)
			if !errors.Is(err, domain.ErrUnsupported) || caps != (task.Capabilities{}) || f.launches.Load() != 0 {
				t.Fatal("missing guard advertised effects", caps, err)
			}
			d := guardDispatch(c, followup, "unguarded")
			r, err := c.Dispatch(context.Background(), d, func(task.Reference) error { return nil })
			if err != nil || r.State != task.Uncertain || f.launches.Load() != 0 {
				t.Fatal("missing guard reached boundary", r, err)
			}
			requireGuardNoRetry(t, c, f, followup, false, d)
			// Follow-up's descending-prefix fixture is not an Observe page.
			// Restore the explicit retained-read page fixture for this query.
			f.handle = nil
			obs, err := c.Observe(context.Background(), clientport.ObserveParams{
				Binding: c.selection.Binding,
				At:      completeRef(),
			})
			if err != nil || obs.Lifecycle != task.Completed || obs.Result != "source-only final" {
				t.Fatal("read compatibility changed", obs, err)
			}
		})
	}
}
func TestDispatchGuardImmutableOptionsAndOriginalIntent(t *testing.T) {
	for _, followup := range []bool{false, true} {
		for _, observed := range []bool{false, true} {
			t.Run(testGuardName(followup, observed), func(t *testing.T) {
				var expected task.Intent
				var seen []task.Intent
				c, f, options := newGuardFixture(t, followup, func(_ context.Context, got task.Intent) error {
					seen = append(seen, got)
					if !reflect.DeepEqual(got, expected) {
						return domain.ErrIdentity
					}
					return nil
				})
				options.RecheckDispatch = func(context.Context, task.Intent) error { return domain.ErrState }
				_ = options
				d := guardDispatch(c, followup, "original-intent")
				expected = d.Intent
				r, err := guardInvoke(c, context.Background(), observed, d, func(task.Reference) error { return nil })
				// Both start and resume check the intent, then turn/start checks it again.
				if err != nil || r.State != task.Known || len(seen) != 2 || len(f.seen("turn/start")) != 1 {
					t.Fatal("hook changed or intent lost", r, err, seen)
				}
				before := len(seen)
				if followup {
					f.handle = func(q fixtureRequest) (any, bool) {
						if q.method == "thread/turns/list" {
							return map[string]any{
								"data": []any{map[string]any{
									"id":     r.Reference.TurnID,
									"status": "inProgress",
								}},
								"nextCursor": nil,
							}, false
						}
						return f.response(q)
					}
				}
				if _, err := c.Observe(context.Background(), clientport.ObserveParams{
					Binding: c.selection.Binding,
					At:      r.Reference,
				}); err != nil {
					t.Fatal(err)
				}
				if len(seen) != before {
					t.Fatal("historical read acquired dispatch authority")
				}
			})
		}
	}
}

// heldSend is a write lock in the hands of a test, and the request before it.
type heldSend struct {
	prior   uint64
	release func()
}

// holdWrites takes the transport's write lock where a sender holds it, in the
// last check before a write, and gives it back with nothing written.
func holdWrites(ws *websocket.Conn) (release func()) {
	held, free, gone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		_ = ws.SendChecked(1, nil, func() error {
			close(held)
			<-free
			return domain.ErrState
		})
	}()
	<-held
	return sync.OnceFunc(func() {
		close(free)
		<-gone
	})
}
