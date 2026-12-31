package task

// Controlled Task owner/journal witnesses. Cancel capability is a scripted
// policy port, not production Codex or native qualification.

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
)

func guardedMutation(s *Service, c context.Context, operation, dispatch string, reference task.Reference) (*mutationResult, error) {
	out, err := s.CancelExact(c, CancelExactCommand{operation, "task-1", dispatch, reference, ""})
	if out == nil {
		return nil, err
	}
	return &mutationResult{out.OperationID, out.TaskID, out.Receipt}, err
}

func TestExactGuardRejectsStaleDispatchAndEveryReferenceComponent(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		for _, kind := range []task.Provider{task.Codex, task.Claude} {
			for _, change := range []string{"dispatch", "thread", "turn", "session", "invocation", "missing-reference", "missing-dispatch"} {
				t.Run(string(action)+"/"+string(kind)+"/"+change, func(t *testing.T) {
					s, j, _, p := setup(kind)
					p.caps.Cancel = true // Controlled capability only.
					create(t, s, kind)

					ref, dispatch := reference(kind, "turn-1"), "create-1"
					switch change {
					case "dispatch":
						dispatch = "foreign"
					case "thread":
						ref.ThreadID = "foreign"
					case "turn":
						ref.TurnID = "foreign"
					case "session":
						ref.SessionID = "foreign"
					case "invocation":
						ref.InvocationID = "foreign"
					case "missing-reference":
						ref = task.Reference{}
					case "missing-dispatch":
						dispatch = ""
					}
					before, _ := j.Read(ctx, "task-1")
					calls, reads := p.calls, p.reads
					_, err := guardedMutation(s, ctx, "guarded", dispatch, ref)
					want := task.ErrIdentity
					if change == "missing-reference" || change == "missing-dispatch" ||
						kind == task.Codex && (change == "session" || change == "invocation") ||
						kind == task.Claude && (change == "thread" || change == "turn") {
						want = task.ErrInvalid
					}
					after, _ := j.Read(ctx, "task-1")
					op, _ := j.Lookup(ctx, "guarded")
					if !errors.Is(err, want) || *after != *before || op != nil || p.calls != calls || p.reads != reads {
						t.Fatal("stale/malformed guard changed journal or reached effect", err, op)
					}
				})
			}
		}
	}
}

// Original RED showed that a separate successful consumer read plus a legacy
// call could target the successor. These exact calls retain the original guard.
func TestExactGuardRejectsSuccessorAfterConsumerRead(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		t.Run(string(action), func(t *testing.T) {
			s, j, _, p := setup(task.Codex)
			create(t, s, task.Codex)

			original, _ := j.Read(ctx, "task-1")
			complete(t, s)
			p.receipt.Reference = reference(task.Codex, "turn-2")
			if _, err := s.ContinueExact(ctx, ContinueExactCommand{"successor", "task-1", "next", "create-1"}); err != nil {
				t.Fatal(err)
			}

			before, _ := j.Read(ctx, "task-1")
			_, err := guardedMutation(s, ctx, "stale-control", original.Task.DispatchID, original.Task.Reference)
			after, _ := j.Read(ctx, "task-1")
			op, _ := j.Lookup(ctx, "stale-control")
			if !errors.Is(err, task.ErrIdentity) || *after != *before || op != nil || p.calls != 2 {
				t.Fatal("successor was substituted", err, op, after)
			}
		})
	}
}

func TestExactGuardKnownRefusedLostACKReplayAndLegacyIsolation(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		for _, kind := range []task.Provider{task.Codex, task.Claude} {
			for _, mode := range []string{"known", "refused", "lost-ack", "lost-finish-ack"} {
				t.Run(string(action)+"/"+string(kind)+"/"+mode, func(t *testing.T) {
					_, j, a, p := setup(kind)
					p.caps.Cancel = true
					owner, route := ownerRoute(t, j)
					s := ownedService(t, route, a, p)
					create(t, s, kind)
					p.receipt.CancelRequested = true
					want := task.Known
					if mode == "refused" {
						want = task.Rejected
						p.receipt = task.Receipt{State: want, Code: "CONTROLLED_REFUSAL"}
					} else if mode == "lost-ack" {
						want = task.Uncertain
						p.dispatchErr = errors.New("controlled lost cancel ACK")
					} else if mode == "lost-finish-ack" {
						j.failFinish = true
						want = task.Uncertain
					}
					ref := reference(kind, "turn-1")
					out, err := guardedMutation(s, ctx, "guarded", "create-1", ref)
					if err != nil || out == nil || out.Receipt.State != want {
						t.Fatal(out, err)
					}
					j.failFinish = false
					retained, _ := j.Lookup(ctx, "guarded")
					if retained.Intent.ExactDispatchID != "create-1" || retained.Intent.Expected != ref {
						t.Fatal("target not durable", retained)
					}
					for _, target := range []struct {
						dispatch string
						ref      task.Reference
					}{{"", ref}, {"create-1", task.Reference{}}} {
						if disclosure, err := guardedMutation(s, ctx, "guarded", target.dispatch, target.ref); !errors.Is(err, task.ErrInvalid) || disclosure != nil {
							t.Fatal("missing guard disclosed original operation", disclosure, err)
						}
					}
					replayWant := want
					if mode == "lost-finish-ack" {
						replayWant = task.Known
					}
					if replay, err := guardedMutation(s, ctx, "guarded", "create-1", ref); err != nil || replay.Receipt.State != replayWant {
						t.Fatal("replay changed original receipt", replay, err)
					}
					changed := ref
					if kind == task.Codex {
						changed.TurnID = "foreign"
					} else {
						changed.InvocationID = "foreign"
					}
					for _, target := range []struct {
						dispatch string
						ref      task.Reference
					}{{"foreign", ref}, {"create-1", changed}} {
						if _, err := guardedMutation(s, ctx, "guarded", target.dispatch, target.ref); !errors.Is(err, task.ErrConflict) {
							t.Fatal("changed guard replayed", err)
						}
					}
					_, err = s.control(ctx, mutationCommand{"guarded", "task-1", "", action}, "")
					if !errors.Is(err, task.ErrConflict) {
						t.Fatal("legacy replay discarded exact guard", err)
					}
					fresh, err := owner.Select(selection(2, "not-original-turn"))
					if err != nil {
						t.Fatal(err)
					}
					// Lookup through a foreign selected epoch retains the existing
					// service contract: classified read uncertainty, no disclosure.
					if disclosure, err := guardedMutation(ownedService(t, fresh, a, p), ctx, "guarded", "create-1", ref); !errors.Is(err, task.ErrUnknown) || disclosure != nil {
						t.Fatal("fresh epoch disclosed old mutation", disclosure, err)
					}
					a.parentDenied = true
					if disclosure, err := guardedMutation(s, ctx, "guarded", "create-1", ref); !errors.Is(err, task.ErrState) || disclosure != nil {
						t.Fatal("revoked parent received mutation receipt", disclosure, err)
					}
					after, _ := j.Lookup(ctx, "guarded")
					if !reflect.DeepEqual(after, retained) || p.calls != 2 {
						t.Fatal("replay changed retained evidence or repeated effect")
					}
					if mode == "lost-ack" {
						snapshot, _ := j.Read(ctx, "task-1")
						if snapshot.Pending != "guarded" || retained.Settled {
							t.Fatal("UNKNOWN cleared", snapshot)
						}
					}
					// A receipt replay may not regain a positive admission.
					if b, err := current(route); b != nil || err != nil && !errors.Is(err, task.ErrUnavailable) {
						t.Fatal("replay restored admission", b, err)
					}
				})
			}
		}
	}
}

func TestExactGuardCannotReplayLegacyOperation(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		for _, mode := range []string{"known", "refused", "lost-ack"} {
			t.Run(string(action)+"/"+mode, func(t *testing.T) {
				s, j, _, p := setup(task.Codex)
				create(t, s, task.Codex)
				if mode == "refused" {
					p.receipt = task.Receipt{State: task.Rejected, Code: "CONTROLLED_REFUSAL"}
				} else if mode == "lost-ack" {
					p.dispatchErr = errors.New("controlled lost ACK")
				}
				if mode != "refused" {
					p.receipt.CancelRequested = true
				}
				if _, err := s.control(ctx, mutationCommand{"legacy", "task-1", "", action}, ""); err != nil {
					t.Fatal(err)
				}
				before, _ := j.Lookup(ctx, "legacy")
				if _, err := guardedMutation(s, ctx, "legacy", "create-1", reference(task.Codex, "turn-1")); !errors.Is(err, task.ErrConflict) {
					t.Fatal("exact guard adopted legacy operation", err)
				}
				after, _ := j.Lookup(ctx, "legacy")
				if !reflect.DeepEqual(after, before) || p.calls != 2 {
					t.Fatal("legacy receipt or effects changed")
				}
			})
		}
	}
}

func TestExactGuardRetainsOriginalReplayAfterKnownSuccessor(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		for _, refusal := range []bool{false, true} {
			t.Run(string(action)+"/"+map[bool]string{false: "known", true: "refused"}[refusal], func(t *testing.T) {
				_, j, a, p := setup(task.Codex)
				owner, old := ownerRoute(t, j)
				s := ownedService(t, old, a, p)
				create(t, s, task.Codex)
				p.receipt.CancelRequested = true
				if refusal {
					p.receipt = task.Receipt{State: task.Rejected, Code: "CONTROLLED_REFUSAL"}
				}
				out, err := guardedMutation(s, ctx, "original-control", "create-1", reference(task.Codex, "turn-1"))
				if err != nil {
					t.Fatal(err)
				}
				complete(t, s)
				fresh, err := owner.Select(selection(2, "next-turn"))
				if err != nil {
					t.Fatal(err)
				}
				p.receipt = task.Receipt{State: task.Known, Lifecycle: task.Running, Reference: reference(task.Codex, "turn-2")}
				if _, err := ownedService(t, fresh, a, p).ContinueExact(ctx, ContinueExactCommand{"successor", "task-1", "next", "create-1"}); err != nil {
					t.Fatal(err)
				}
				before, _ := j.Read(ctx, "task-1")
				if replay, err := guardedMutation(s, ctx, "original-control", "create-1", reference(task.Codex, "turn-1")); err != nil || *replay != *out {
					t.Fatal("old receipt replaced by new dispatch", replay, err)
				}
				if _, err := guardedMutation(s, ctx, "original-control", "successor", reference(task.Codex, "turn-2")); !errors.Is(err, task.ErrConflict) {
					t.Fatal("same operation retargeted successor", err)
				}
				after, _ := j.Read(ctx, "task-1")
				if *before != *after || p.calls != 3 {
					t.Fatal("replay altered newer task")
				}
			})
		}
	}
}

func TestExactControlSameOperationRaceRetainsLateAuthorityFence(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		for _, state := range []task.ReceiptState{task.Known, task.Rejected, task.Uncertain} {
			for _, withdrawal := range []string{"unchanged", "parent", "binding", "caller"} {
				t.Run(string(action)+"/"+string(state)+"/"+withdrawal, func(t *testing.T) {
					_, j, base, p := setup(task.Codex)
					a := &parentWindowAuthority{fakeAuthority: base, parent: request(task.Codex).Parent}
					_, route := ownerRoute(t, j)
					winner, err := NewOwned(route, a, map[task.Provider]client.Provider{task.Codex: p}, intent.Fingerprint, providerclient.NewProgress)
					if err != nil {
						t.Fatal(err)
					}
					create(t, winner, task.Codex)
					p.receipt.CancelRequested = true
					if state == task.Rejected {
						p.receipt = task.Receipt{State: state, Code: "CONTROLLED_REFUSAL"}
					} else if state == task.Uncertain {
						p.dispatchErr = errors.New("controlled lost ACK")
					}
					barrier := &deliveryAdmissionBarrier{SelectedJournal: route, entered: make(chan struct{}), release: make(chan struct{})}
					loser, err := NewOwned(barrier, a, map[task.Provider]client.Provider{task.Codex: p}, intent.Fingerprint, providerclient.NewProgress)
					if err != nil {
						t.Fatal(err)
					}
					c, cancel := context.WithCancel(ctx)
					defer cancel()
					type result struct {
						out *mutationResult
						err error
					}
					done := make(chan result, 1)
					go func() {
						out, err := guardedMutation(loser, c, "delivery", "create-1", reference(task.Codex, "turn-1"))
						done <- result{out, err}
					}()
					await(t, barrier.entered)
					if out, err := guardedMutation(winner, ctx, "delivery", "create-1", reference(task.Codex, "turn-1")); err != nil || out.Receipt.State != state {
						t.Fatal(out, err)
					}
					original, _ := j.Lookup(ctx, "delivery")
					want := task.ErrState
					switch withdrawal {
					case "parent":
						a.withdrawn = true
					case "binding":
						a.denied = true
					case "caller":
						cancel()
						want = context.Canceled
					}
					close(barrier.release)
					out := <-done
					if withdrawal == "unchanged" {
						if out.err != nil || out.out == nil || out.out.Receipt.State != state {
							t.Fatal(out)
						}
					} else if state != task.Rejected {
						// The effect happened or may have: unknown, with no receipt.
						if out.err != nil || out.out == nil || out.out.Receipt != (task.Receipt{State: task.Uncertain}) {
							t.Fatal("withdrawn caller was not told unknown", out)
						}
					} else if !errors.Is(out.err, want) || out.out != nil {
						t.Fatal("withdrawn caller received receipt", out)
					}
					retained, _ := j.Lookup(ctx, "delivery")
					if !reflect.DeepEqual(original, retained) || p.calls != 2 {
						t.Fatal("race changed evidence or replayed effect")
					}
				})
			}
		}
	}
}

func TestExactGuardParentWithdrawalRetainsPublishedIntentAndReceipt(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		for _, cut := range []string{"admit", "finish"} {
			t.Run(string(action)+"/"+cut, func(t *testing.T) {
				_, base, authority, p := setup(task.Codex)
				a := &parentWindowAuthority{fakeAuthority: authority, parent: request(task.Codex).Parent}
				j := &parentWindowJournal{fakeJournal: base}
				_, route := ownerRoute(t, j)
				s, err := NewOwned(route, a, map[task.Provider]client.Provider{task.Codex: p}, intent.Fingerprint, providerclient.NewProgress)
				if err != nil {
					t.Fatal(err)
				}
				create(t, s, task.Codex)
				p.receipt.CancelRequested = true
				withdraw := func() { a.withdrawn = true }
				if cut == "admit" {
					j.afterAdmit = withdraw
				} else {
					j.afterFinish = withdraw
				}
				out, err := guardedMutation(s, ctx, "guarded", "create-1", reference(task.Codex, "turn-1"))
				if cut == "admit" {
					if err != nil || out == nil || out.Receipt.State != task.Uncertain {
						t.Fatal("published intent misclassified", out, err)
					}
				} else if err != nil || out == nil || out.Receipt != (task.Receipt{State: task.Uncertain}) {
					t.Fatal("completed effect refused or disclosed", out, err)
				}
				op, _ := j.Lookup(ctx, "guarded")
				snapshot, _ := j.Read(ctx, "task-1")
				if op.Intent.ExactDispatchID != "create-1" || op.Intent.Expected != reference(task.Codex, "turn-1") || op.Intent.Parent != request(task.Codex).Parent || op.Settled != (cut == "finish") || (snapshot.Pending == "guarded") != (cut == "admit") {
					t.Fatal("published evidence changed", op, snapshot)
				}
				if cut == "admit" {
					if p.calls != 1 {
						t.Fatal("withdrawal reached effect")
					}
				} else if p.calls != 2 {
					t.Fatal("wrong effect count")
				}
				a.withdrawn = false
				j.afterAdmit = nil
				j.afterFinish = nil
				want := task.Uncertain
				if cut == "finish" {
					want = task.Known
				}
				if replay, err := guardedMutation(s, ctx, "guarded", "create-1", reference(task.Codex, "turn-1")); err != nil || replay.Receipt.State != want {
					t.Fatal("replay did not retain original evidence", replay, err)
				}
				retained, _ := j.Lookup(ctx, "guarded")
				if !reflect.DeepEqual(op, retained) {
					t.Fatal("replay settled or changed original operation")
				}
			})
		}
	}
}

func TestExactGuardRefusalStaysRefusedAfterLateWithdrawal(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		t.Run(string(action), func(t *testing.T) {
			_, base, authority, p := setup(task.Codex)
			a := &parentWindowAuthority{fakeAuthority: authority, parent: request(task.Codex).Parent}
			j := &parentWindowJournal{fakeJournal: base}
			_, route := ownerRoute(t, j)
			s, err := NewOwned(route, a, map[task.Provider]client.Provider{task.Codex: p}, intent.Fingerprint, providerclient.NewProgress)
			if err != nil {
				t.Fatal(err)
			}
			create(t, s, task.Codex)
			p.receipt = task.Receipt{State: task.Rejected, Code: "CONTROLLED_REFUSAL"}
			j.afterFinish = func() { a.withdrawn = true }
			if out, err := guardedMutation(s, ctx, "guarded", "create-1", reference(task.Codex, "turn-1")); !errors.Is(err, task.ErrState) || out != nil {
				t.Fatal("refusal became another outcome", out, err)
			}
		})
	}
}

func TestExactGuardSameOperationRaceCannotAdoptLegacyIntent(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		t.Run(string(action), func(t *testing.T) {
			_, j, a, p := setup(task.Codex)
			_, route := ownerRoute(t, j)
			winner := ownedService(t, route, a, p)
			create(t, winner, task.Codex)
			p.receipt.CancelRequested = true
			barrier := &deliveryAdmissionBarrier{SelectedJournal: route, entered: make(chan struct{}), release: make(chan struct{})}
			loser, err := NewOwned(barrier, a, map[task.Provider]client.Provider{task.Codex: p}, intent.Fingerprint, providerclient.NewProgress)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				_, err := guardedMutation(loser, ctx, "same-operation", "create-1", reference(task.Codex, "turn-1"))
				done <- err
			}()
			await(t, barrier.entered)
			_, err = winner.control(ctx, mutationCommand{"same-operation", "task-1", "", action}, "")
			if err != nil {
				t.Fatal(err)
			}
			original, _ := j.Lookup(ctx, "same-operation")
			close(barrier.release)
			if err := awaitError(t, done); !errors.Is(err, task.ErrConflict) {
				t.Fatal("retained mismatching race intent was not an operation conflict", err)
			}
			retained, _ := j.Lookup(ctx, "same-operation")
			if !reflect.DeepEqual(original, retained) || retained.Intent.ExactDispatchID != "" || p.calls != 2 {
				t.Fatal("race altered legacy evidence")
			}
		})
	}
}

func TestControlRefusesInvalidCommandsBeforeAnyEffect(t *testing.T) {
	s, j, _, p := setup(task.Codex)
	create(t, s, task.Codex)
	calls, ops := p.calls, len(j.ops)
	for name, cmd := range map[string]mutationCommand{
		"create is not a control action": {OperationID: "op-1", TaskID: "task-1", Message: "text", Action: task.Create},
		"cancel carries no message":      {OperationID: "op-2", TaskID: "task-1", Message: "text", Action: task.Cancel},
		"missing operation id":           {TaskID: "task-1", Message: "text", Action: task.Message},
	} {
		if out, err := s.control(ctx, cmd, ""); out != nil || !errors.Is(err, task.ErrInvalid) {
			t.Fatalf("%s: %+v %v", name, out, err)
		}
	}
	if out, err := s.ContinueExact(ctx, ContinueExactCommand{OperationID: "op-3", TaskID: "task-1", Message: "text"}); out != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("continue without dispatch: %+v %v", out, err)
	}
	if p.calls != calls || len(j.ops) != ops {
		t.Fatalf("refused control had effects: calls %d->%d ops %d->%d", calls, p.calls, ops, len(j.ops))
	}
}

func TestUnsupportedAndWrongProviderControlHaveNoEffect(t *testing.T) {
	s, _, _, f := setup(task.Claude)
	create(t, s, task.Claude)
	for _, action := range []task.Action{task.Message, task.Cancel, task.Continue} {
		_, err := s.control(ctx, mutationCommand{"control-" + string(action), "task-1", "follow-up", action}, "")
		if err == nil {
			t.Fatal(action)
		}
	}
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
	_, err := s.control(ctx, mutationCommand{"resume", "task-1", "follow-up", task.Resume}, "")
	if !errors.Is(err, task.ErrState) {
		t.Fatal(err)
	}
}

func TestContinuationMustKeepSessionAndChangeTurn(t *testing.T) {
	for _, p := range []task.Provider{task.Codex, task.Claude} {
		t.Run(string(p), func(t *testing.T) {
			s, j, _, f := setup(p)
			create(t, s, p)
			complete(t, s)
			action := task.Continue
			if p == task.Claude {
				action = task.Resume
			}
			f.receipt.Reference = reference(p, "turn-2")
			r, err := s.control(ctx, mutationCommand{"follow-up", "task-1", "next message", action}, "")
			if err != nil || r.Receipt.State != task.Known {
				t.Fatalf("%+v %v", r, err)
			}
			snapshot, _ := j.Read(ctx, "task-1")
			if snapshot.Task.Reference != reference(p, "turn-2") || snapshot.Task.DispatchID != "follow-up" || snapshot.Task.Result != "" {
				t.Fatal(snapshot)
			}
			// Repeat the earlier create/result receipt after a later turn: historical proof.
			create(t, s, p)
			if f.calls != 2 {
				t.Fatal(f.calls)
			}
		})
	}
	for _, ref := range []task.Reference{{ThreadID: "foreign", TurnID: "turn-2"}, {ThreadID: "thread", TurnID: "turn-1"}} {
		s, _, _, f := setup(task.Codex)
		create(t, s, task.Codex)
		complete(t, s)
		f.receipt.Reference = ref
		r, err := s.control(ctx, mutationCommand{"follow-up", "task-1", "next", task.Continue}, "")
		if err != nil || r.Receipt.State != task.Uncertain {
			t.Fatalf("%+v %v", r, err)
		}
		_, err = s.control(ctx, mutationCommand{"new-key", "task-1", "next", task.Continue}, "")
		if !errors.Is(err, task.ErrUnknown) || f.calls != 2 {
			t.Fatal(err, f.calls)
		}
	}
}

func TestCancelAcknowledgementIsNotTerminal(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	f.receipt.CancelRequested = true
	r, err := s.control(ctx, mutationCommand{"cancel", "task-1", "", task.Cancel}, "")
	if err != nil || !r.Receipt.CancelRequested {
		t.Fatal(r, err)
	}
	f.observation.Lifecycle = task.Running
	f.observation.Result = ""
	status, err := observed(s)
	if err != nil || status.Lifecycle != task.Running || !status.CancelRequested {
		t.Fatal(status, err)
	}
	f.observation.Lifecycle = task.Interrupted
	result, err := observed(s)
	if err != nil || result.Lifecycle != task.Interrupted || !result.Lifecycle.Terminal() {
		t.Fatal(result, err)
	}
}

func TestMessageMustAcknowledgeExactActiveTurn(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	f.receipt.Reference.TurnID = "foreign"
	r, err := s.control(ctx, mutationCommand{"steer", "task-1", "adjust task", task.Message}, "")
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
	_, err = s.control(ctx, mutationCommand{"another-steer", "task-1", "adjust task", task.Message}, "")
	if !errors.Is(err, task.ErrUnknown) || f.calls != 2 {
		t.Fatal(err, f.calls)
	}
}

func TestCancelReceiptCannotPretendTerminalProof(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	f.receipt.CancelRequested = true
	f.receipt.Lifecycle = task.Interrupted
	r, err := s.control(ctx, mutationCommand{"cancel", "task-1", "", task.Cancel}, "")
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
}

func TestClaudeCancelNeedsExplicitCapabilityAndSameInvocation(t *testing.T) {
	s, _, _, f := setup(task.Claude)
	create(t, s, task.Claude)
	f.caps.Cancel = true
	f.receipt.CancelRequested = true
	r, err := s.control(ctx, mutationCommand{"cancel", "task-1", "", task.Cancel}, "")
	if err != nil || r.Receipt.State != task.Known || r.Receipt.Reference.InvocationID != "create-1" {
		t.Fatal(r, err)
	}
}

type deliveryAdmissionBarrier struct {
	repo.SelectedJournal
	entered, release chan struct{}
}

func (j *deliveryAdmissionBarrier) Admit(ctx context.Context, i task.Intent, revision uint64, next task.Task) (*repo.Admission, error) {
	close(j.entered)
	<-j.release
	return j.SelectedJournal.Admit(ctx, i, revision, next)
}
