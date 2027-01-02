package turn

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCancelClosesAdmissionWithoutClaimingProviderTermination(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	_, r := ownerRoute(t, j)
	s := ownedService(t, r, a, f)
	create(t, s, task.Codex)
	f.receipt.CancelRequested = true
	f.dispatch = func(func(task.Reference) error) { requireAbsent(t, r, false) }
	result, err := s.change(ctx, command{
		OperationID: "cancel",
		TaskID:      "task-1",
		Action:      task.Cancel,
	})
	if err != nil || !result.Receipt.CancelRequested {
		t.Fatalf("cancel: %+v %v", result, err)
	}
	requireAbsent(t, r, false)
	snap, _ := j.FindTask(ctx, "task-1")
	if snap.Task.Lifecycle() != task.Running || snap.Task.Admission().State != task.AdmissionRevoked {
		t.Fatalf("cancel treated as terminal: %+v", snap)
	}
}

// A stop that was not sent leaves the run going without a request to cancel it.
// Its admission is withdrawn all the same: nothing more is sent to that turn.
func TestAStoppedTurnIsNotSentAnotherMessage(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	_, r := ownerRoute(t, j)
	s := ownedService(t, r, a, f)
	create(t, s, task.Codex)
	known := f.receipt
	f.receipt = task.Receipt{
		State: task.Rejected,
		Code:  task.NotSent,
	}
	if _, err := s.change(ctx, command{
		OperationID: "cancel",
		TaskID:      "task-1",
		Action:      task.Cancel,
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := j.FindTask(ctx, "task-1")
	if err != nil || snap.Pending != "" || snap.Task.Lifecycle() != task.Running || snap.Task.CancelRequested() || snap.Task.Admission().State != task.AdmissionRevoked {
		t.Fatalf("stop that was not sent: %+v %v", snap, err)
	}
	f.receipt = known
	calls := f.calls
	if _, err := s.change(ctx, command{"steer", "task-1", "steer", task.Message}); !errors.Is(err, domain.ErrState) {
		t.Fatal("stopped turn admitted a message", err)
	}
	if op, err := j.FindOperation(ctx, "steer"); err != nil || op != nil || f.calls != calls {
		t.Fatal("message left a trace", op, err, f.calls)
	}
}

func TestOwnedContinueExactRequiresFreshEpochAndKeepsProviderLineage(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	o, old := ownerRoute(t, j)
	s := ownedService(t, old, a, f)
	create(t, s, task.Codex)
	complete(t, s)
	req := continueCommand{"follow-up", "task-1", "next", "create-1"}
	if _, err := s.ContinueExact(ctx, req); !errors.Is(err, domain.ErrState) {
		t.Fatal("closed epoch revived", err)
	}
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
	r, err := o.Select(selection(2, "exact-followup-turn"))
	if err != nil {
		t.Fatal(err)
	}
	followup := ownedService(t, r, a, f)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	f.dispatch = func(func(task.Reference) error) {
		op, err := j.FindOperation(ctx, req.OperationID)
		if err != nil || op == nil || op.Intent.Expected != reference(task.Codex, "turn-1") || op.Intent.Binding != a.binding || op.Intent.Admission.TaskEpoch != 2 || op.Intent.Admission.TurnID != "exact-followup-turn" || op.Intent.Admission.TurnID == old.Selection().TurnID {
			t.Fatal("exact dispatch or fresh trusted admission changed", op, err)
		}
		requireActive(t, r)
	}
	out, err := followup.ContinueExact(ctx, req)
	if err != nil || out.Receipt.State != task.Known || out.Receipt.Reference.ThreadID != "thread" || out.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal(out, err)
	}
	if _, err := followup.ContinueExact(ctx, req); err != nil || f.calls != 2 {
		t.Fatal("owned replay dispatched", err)
	}
	f.dispatch = nil
	f.observation.Reference = f.receipt.Reference
	complete(t, followup)
	third, err := o.Select(selection(3, "third-farol-turn"))
	if err != nil {
		t.Fatal(err)
	}
	thirdService := ownedService(t, third, a, f)
	if _, err := thirdService.ContinueExact(ctx, continueCommand{"third", "task-1", "next", "create-1"}); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("old parent replaced with latest", err)
	}
	if f.calls != 2 {
		t.Fatal(f.calls)
	}
	f.receipt.Reference = reference(task.Codex, "turn-3")
	out, err = thirdService.ContinueExact(ctx, continueCommand{"third", "task-1", "next", "follow-up"})
	if err != nil || out.Receipt.Reference != reference(task.Codex, "turn-3") || f.calls != 3 {
		t.Fatal(out, err)
	}
	stored, _ := j.FindTask(ctx, "task-1")
	if stored.Task.DispatchID() != "third" || stored.Task.Binding() != a.binding || stored.Task.Admission().Binding.TaskEpoch != 3 {
		t.Fatal(stored)
	}
}

func TestOwnedContinueExactUnknownDoesNotReactivateAdmission(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	o, old := ownerRoute(t, j)
	s := ownedService(t, old, a, f)
	create(t, s, task.Codex)
	complete(t, s)
	r, err := o.Select(selection(2, "unknown-followup-turn"))
	if err != nil {
		t.Fatal(err)
	}
	followup := ownedService(t, r, a, f)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	f.progress = []task.Reference{f.receipt.Reference}
	f.dispatchErr = errors.New("lost followup acknowledgement")
	req := continueCommand{"follow-up", "task-1", "next", "create-1"}
	out, err := followup.ContinueExact(ctx, req)
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	requireAbsent(t, r, true)
	if replay, err := followup.ContinueExact(ctx, req); err != nil || replay.Receipt.State != task.Uncertain {
		t.Fatal(replay, err)
	}
	requireAbsent(t, r, true)
	third, err := o.Select(selection(3, "cannot-replay-turn"))
	if err != nil {
		t.Fatal(err)
	}
	thirdService := ownedService(t, third, a, f)
	if _, err := thirdService.ContinueExact(ctx, continueCommand{"new-key", "task-1", "next", "create-1"}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("pending work replayed under fresh epoch", err)
	}
	if f.calls != 2 {
		t.Fatal("unknown effect duplicated", f.calls)
	}
	op, _ := j.FindOperation(ctx, req.OperationID)
	if op.Settled || op.Lineage != reference(task.Codex, "turn-2") || op.Intent.Admission.TaskEpoch != 2 {
		t.Fatal(op)
	}
}

// Controlled Task owner/journal witnesses. Cancel capability is a scripted
// policy port, not production Codex or native qualification.

func guardedMutation(s driven, c context.Context, operation, dispatch string, reference task.Reference) (*answer, error) {
	out, err := s.CancelExact(c, cancelCommand{operation, "task-1", dispatch, reference, ""})
	if out == nil {
		return nil, err
	}
	return &answer{out.OperationID, out.TaskID, out.Receipt}, err
}

func TestExactGuardRejectsStaleDispatchAndEveryReferenceComponent(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		for _, kind := range []task.Provider{task.Codex} {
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
					before, _ := j.FindTask(ctx, "task-1")
					calls, reads := p.calls, p.reads
					_, err := guardedMutation(s, ctx, "guarded", dispatch, ref)
					want := domain.ErrIdentity
					if change == "missing-reference" || change == "missing-dispatch" ||
						kind == task.Codex && (change == "session" || change == "invocation") {
						want = domain.ErrInvalid
					}
					after, _ := j.FindTask(ctx, "task-1")
					op, _ := j.FindOperation(ctx, "guarded")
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

			original, _ := j.FindTask(ctx, "task-1")
			complete(t, s)
			s = s.following(t, 2)
			p.receipt.Reference = reference(task.Codex, "turn-2")
			if _, err := s.ContinueExact(ctx, continueCommand{"successor", "task-1", "next", "create-1"}); err != nil {
				t.Fatal(err)
			}

			before, _ := j.FindTask(ctx, "task-1")
			_, err := guardedMutation(s, ctx, "stale-control", original.Task.DispatchID(), original.Task.Reference())
			after, _ := j.FindTask(ctx, "task-1")
			op, _ := j.FindOperation(ctx, "stale-control")
			if !errors.Is(err, domain.ErrIdentity) || *after != *before || op != nil || p.calls != 2 {
				t.Fatal("successor was substituted", err, op, after)
			}
		})
	}
}

func TestExactGuardKnownRefusedLostACKReplayAndLegacyIsolation(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		for _, kind := range []task.Provider{task.Codex} {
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
						p.receipt = task.Receipt{
							State: want,
							Code:  "CONTROLLED_REFUSAL",
						}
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
					retained, _ := j.FindOperation(ctx, "guarded")
					if retained.Intent.ExactDispatchID != "create-1" || retained.Intent.Expected != ref {
						t.Fatal("target not durable", retained)
					}
					for _, target := range []struct {
						dispatch string
						ref      task.Reference
					}{{"", ref}, {"create-1", task.Reference{}}} {
						if disclosure, err := guardedMutation(s, ctx, "guarded", target.dispatch, target.ref); !errors.Is(err, domain.ErrInvalid) || disclosure != nil {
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
						if _, err := guardedMutation(s, ctx, "guarded", target.dispatch, target.ref); !errors.Is(err, domain.ErrConflict) {
							t.Fatal("changed guard replayed", err)
						}
					}
					_, _, err = s.replay(ctx, capabilityport.HandoffEffect{
						Action:      action,
						OperationID: "guarded",
						TaskID:      "task-1",
					}, "", nil)
					if !errors.Is(err, domain.ErrConflict) {
						t.Fatal("legacy replay discarded exact guard", err)
					}
					fresh, err := owner.Select(selection(2, "not-original-turn"))
					if err != nil {
						t.Fatal(err)
					}
					// Lookup through a foreign selected epoch retains the existing
					// service contract: classified read uncertainty, no disclosure.
					if disclosure, err := guardedMutation(ownedService(t, fresh, a, p), ctx, "guarded", "create-1", ref); !errors.Is(err, domain.ErrUnknown) || disclosure != nil {
						t.Fatal("fresh epoch disclosed old mutation", disclosure, err)
					}
					a.denied = true
					if disclosure, err := guardedMutation(s, ctx, "guarded", "create-1", ref); !errors.Is(err, domain.ErrState) || disclosure != nil {
						t.Fatal("revoked parent received mutation receipt", disclosure, err)
					}
					after, _ := j.FindOperation(ctx, "guarded")
					if !reflect.DeepEqual(after, retained) || p.calls != 2 {
						t.Fatal("replay changed retained evidence or repeated effect")
					}
					if mode == "lost-ack" {
						snapshot, _ := j.FindTask(ctx, "task-1")
						if snapshot.Pending != "guarded" || retained.Settled {
							t.Fatal("UNKNOWN cleared", snapshot)
						}
					}
					// A receipt replay may not regain a positive admission.
					if b, err := current(route); b != nil || err != nil && !errors.Is(err, domain.ErrUnavailable) {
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
					p.receipt = task.Receipt{
						State: task.Rejected,
						Code:  "CONTROLLED_REFUSAL",
					}
				} else if mode == "lost-ack" {
					p.dispatchErr = errors.New("controlled lost ACK")
				}
				if mode != "refused" {
					p.receipt.CancelRequested = true
				}
				if _, err := s.legacy(t, command{"legacy", "task-1", "", action}); err != nil {
					t.Fatal(err)
				}
				before, _ := j.FindOperation(ctx, "legacy")
				if _, err := guardedMutation(s, ctx, "legacy", "create-1", reference(task.Codex, "turn-1")); !errors.Is(err, domain.ErrConflict) {
					t.Fatal("exact guard adopted legacy operation", err)
				}
				after, _ := j.FindOperation(ctx, "legacy")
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
			t.Run(string(action)+"/"+map[bool]string{
				false: "known",
				true:  "refused",
			}[refusal], func(t *testing.T) {
				_, j, a, p := setup(task.Codex)
				owner, old := ownerRoute(t, j)
				s := ownedService(t, old, a, p)
				create(t, s, task.Codex)
				p.receipt.CancelRequested = true
				if refusal {
					p.receipt = task.Receipt{
						State: task.Rejected,
						Code:  "CONTROLLED_REFUSAL",
					}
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
				p.receipt = task.Receipt{
					State:     task.Known,
					Lifecycle: task.Running,
					Reference: reference(task.Codex, "turn-2"),
				}
				if _, err := ownedService(t, fresh, a, p).ContinueExact(ctx, continueCommand{"successor", "task-1", "next", "create-1"}); err != nil {
					t.Fatal(err)
				}
				before, _ := j.FindTask(ctx, "task-1")
				if replay, err := guardedMutation(s, ctx, "original-control", "create-1", reference(task.Codex, "turn-1")); err != nil || *replay != *out {
					t.Fatal("old receipt replaced by new dispatch", replay, err)
				}
				if _, err := guardedMutation(s, ctx, "original-control", "successor", reference(task.Codex, "turn-2")); !errors.Is(err, domain.ErrConflict) {
					t.Fatal("same operation retargeted successor", err)
				}
				after, _ := j.FindTask(ctx, "task-1")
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
			for _, withdrawal := range []string{"unchanged", "binding", "caller"} {
				t.Run(string(action)+"/"+string(state)+"/"+withdrawal, func(t *testing.T) {
					_, j, base, p := setup(task.Codex)
					a := base
					_, route := ownerRoute(t, j)
					winner, err := build(route, a, p, true)
					if err != nil {
						t.Fatal(err)
					}
					create(t, winner, task.Codex)
					p.receipt.CancelRequested = true
					if state == task.Rejected {
						p.receipt = task.Receipt{
							State: state,
							Code:  "CONTROLLED_REFUSAL",
						}
					} else if state == task.Uncertain {
						p.dispatchErr = errors.New("controlled lost ACK")
					}
					barrier := &deliveryAdmissionBarrier{
						SelectedJournal: route,
						entered:         make(chan struct{}),
						release:         make(chan struct{}),
					}
					loser, err := build(barrier, a, p, true)
					if err != nil {
						t.Fatal(err)
					}
					c, cancel := context.WithCancel(ctx)
					defer cancel()
					type result struct {
						out *answer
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
					original, _ := j.FindOperation(ctx, "delivery")
					want := domain.ErrState
					switch withdrawal {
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
					retained, _ := j.FindOperation(ctx, "delivery")
					if !reflect.DeepEqual(original, retained) || p.calls != 2 {
						t.Fatal("race changed evidence or replayed effect")
					}
				})
			}
		}
	}
}

func TestExactGuardLateWithdrawalRetainsPublishedIntentAndReceipt(t *testing.T) {
	for _, action := range []task.Action{task.Cancel} {
		for _, cut := range []string{"admit", "finish"} {
			t.Run(string(action)+"/"+cut, func(t *testing.T) {
				_, base, authority, p := setup(task.Codex)
				a := authority
				j := &windowJournal{fakeJournal: base}
				_, route := ownerRoute(t, j)
				s, err := build(route, a, p, true)
				if err != nil {
					t.Fatal(err)
				}
				create(t, s, task.Codex)
				p.receipt.CancelRequested = true
				withdraw := func() { a.denied = true }
				if cut == "admit" {
					j.afterAdmit = withdraw
				} else {
					j.afterFinish = withdraw
				}
				out, err := guardedMutation(s, ctx, "guarded", "create-1", reference(task.Codex, "turn-1"))
				refused := task.Receipt{
					State: task.Rejected,
					Code:  "TASK_AUTHORITY_REFUSED",
				}
				if cut == "admit" {
					if err != nil || out == nil || out.Receipt != refused {
						t.Fatal("published intent misclassified", out, err)
					}
				} else if err != nil || out == nil || out.Receipt != (task.Receipt{State: task.Uncertain}) {
					t.Fatal("completed effect refused or disclosed", out, err)
				}
				op, _ := j.FindOperation(ctx, "guarded")
				snapshot, _ := j.FindTask(ctx, "task-1")
				if op.Intent.ExactDispatchID != "create-1" || op.Intent.Expected != reference(task.Codex, "turn-1") || !op.Settled || snapshot.Pending != "" {
					t.Fatal("published evidence changed", op, snapshot)
				}
				if cut == "admit" {
					if p.calls != 1 {
						t.Fatal("withdrawal reached effect")
					}
				} else if p.calls != 2 {
					t.Fatal("wrong effect count")
				}
				a.denied = false
				j.afterAdmit = nil
				j.afterFinish = nil
				want := task.Rejected
				if cut == "finish" {
					want = task.Known
				}
				if replay, err := guardedMutation(s, ctx, "guarded", "create-1", reference(task.Codex, "turn-1")); err != nil || replay.Receipt.State != want {
					t.Fatal("replay did not retain original evidence", replay, err)
				}
				retained, _ := j.FindOperation(ctx, "guarded")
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
			a := authority
			j := &windowJournal{fakeJournal: base}
			_, route := ownerRoute(t, j)
			s, err := build(route, a, p, true)
			if err != nil {
				t.Fatal(err)
			}
			create(t, s, task.Codex)
			p.receipt = task.Receipt{
				State: task.Rejected,
				Code:  "CONTROLLED_REFUSAL",
			}
			j.afterFinish = func() { a.denied = true }
			if out, err := guardedMutation(s, ctx, "guarded", "create-1", reference(task.Codex, "turn-1")); !errors.Is(err, domain.ErrState) || out != nil {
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
			barrier := &deliveryAdmissionBarrier{
				SelectedJournal: route,
				entered:         make(chan struct{}),
				release:         make(chan struct{}),
			}
			loser, err := build(barrier, a, p, true)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				_, err := guardedMutation(loser, ctx, "same-operation", "create-1", reference(task.Codex, "turn-1"))
				done <- err
			}()
			await(t, barrier.entered)
			_, err = winner.legacy(t, command{"same-operation", "task-1", "", action})
			if err != nil {
				t.Fatal(err)
			}
			original, _ := j.FindOperation(ctx, "same-operation")
			close(barrier.release)
			if err := awaitError(t, done); !errors.Is(err, domain.ErrConflict) {
				t.Fatal("retained mismatching race intent was not an operation conflict", err)
			}
			retained, _ := j.FindOperation(ctx, "same-operation")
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
	for name, e := range map[string]capabilityport.HandoffEffect{
		"create without a message":  {OperationID: "op-1", TaskID: "task-1", Action: task.Create},
		"message without a message": {OperationID: "op-2", TaskID: "task-1", DispatchID: "create-1", Action: task.Message},
		"missing operation id":      {TaskID: "task-1", Message: "text", DispatchID: "create-1", Action: task.Message},
		"continue without dispatch": {OperationID: "op-3", TaskID: "task-1", Message: "text", Action: task.Continue},
		"cancel without dispatch": {
			OperationID: "op-4",
			TaskID:      "task-1",
			Expected:    reference(task.Codex, "turn-1"),
			Action:      task.Cancel,
		},
	} {
		if receipt, err := s.Apply(ctx, e); receipt != (task.Receipt{}) || !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("%s: %+v %v", name, receipt, err)
		}
	}
	if p.calls != calls || len(j.ops) != ops {
		t.Fatalf("refused control had effects: calls %d->%d ops %d->%d", calls, p.calls, ops, len(j.ops))
	}
}

func TestUnsupportedAndWrongProviderControlHaveNoEffect(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	f.caps = task.Capabilities{Create: true}
	create(t, s, task.Codex)
	for _, action := range []task.Action{task.Message, task.Cancel, task.Continue, task.Resume} {
		_, err := s.change(ctx, command{"control-" + string(action), "task-1", "follow-up", action})
		if action == task.Cancel {
			_, err = s.change(ctx, command{"control-" + string(action), "task-1", "", action})
		}
		if !errors.Is(err, domain.ErrUnsupported) {
			t.Fatal(action, err)
		}
	}
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
}

func TestContinuationMustKeepSessionAndChangeTurn(t *testing.T) {
	for _, p := range []task.Provider{task.Codex} {
		t.Run(string(p), func(t *testing.T) {
			s, j, _, f := setup(p)
			create(t, s, p)
			complete(t, s)
			first := s
			s = s.following(t, 2)
			f.receipt.Reference = reference(p, "turn-2")
			r, err := s.change(ctx, command{"follow-up", "task-1", "next message", task.Continue})
			if err != nil || r.Receipt.State != task.Known {
				t.Fatalf("%+v %v", r, err)
			}
			snapshot, _ := j.FindTask(ctx, "task-1")
			if snapshot.Task.Reference() != reference(p, "turn-2") || snapshot.Task.DispatchID() != "follow-up" || snapshot.Task.Result() != "" {
				t.Fatal(snapshot)
			}
			// Repeat the earlier create/result receipt after a later turn: historical proof.
			create(t, first, p)
			if f.calls != 2 {
				t.Fatal(f.calls)
			}
		})
	}
	for _, ref := range []task.Reference{{ThreadID: "foreign", TurnID: "turn-2"}, {ThreadID: "thread", TurnID: "turn-1"}} {
		s, _, _, f := setup(task.Codex)
		create(t, s, task.Codex)
		complete(t, s)
		s = s.following(t, 2)
		f.receipt.Reference = ref
		r, err := s.change(ctx, command{"follow-up", "task-1", "next", task.Continue})
		if err != nil || r.Receipt.State != task.Uncertain {
			t.Fatalf("%+v %v", r, err)
		}
		_, err = s.change(ctx, command{"new-key", "task-1", "next", task.Continue})
		if !errors.Is(err, domain.ErrUnknown) || f.calls != 2 {
			t.Fatal(err, f.calls)
		}
	}
}

func TestCancelAcknowledgementIsNotTerminal(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	f.receipt.CancelRequested = true
	r, err := s.change(ctx, command{"cancel", "task-1", "", task.Cancel})
	if err != nil || !r.Receipt.CancelRequested {
		t.Fatal(r, err)
	}
	f.observation.Lifecycle = task.Running
	f.observation.Result = ""
	status, err := observed(s)
	if err != nil || status.Lifecycle() != task.Running || !status.CancelRequested() {
		t.Fatal(status, err)
	}
	f.observation.Lifecycle = task.Interrupted
	result, err := observed(s)
	if err != nil || result.Lifecycle() != task.Interrupted || !result.Lifecycle().Terminal() {
		t.Fatal(result, err)
	}
}

func TestMessageMustAcknowledgeExactActiveTurn(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	f.receipt.Reference.TurnID = "foreign"
	r, err := s.change(ctx, command{"steer", "task-1", "adjust task", task.Message})
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
	_, err = s.change(ctx, command{"another-steer", "task-1", "adjust task", task.Message})
	if !errors.Is(err, domain.ErrUnknown) || f.calls != 2 {
		t.Fatal(err, f.calls)
	}
}

func TestCancelReceiptCannotPretendTerminalProof(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	f.receipt.CancelRequested = true
	f.receipt.Lifecycle = task.Interrupted
	r, err := s.change(ctx, command{"cancel", "task-1", "", task.Cancel})
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
}

type deliveryAdmissionBarrier struct {
	capabilityport.SelectedJournal
	entered chan struct{}
	release chan struct{}
}

func (j *deliveryAdmissionBarrier) AdmitTask(ctx context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	close(j.entered)
	<-j.release
	return j.SelectedJournal.AdmitTask(ctx, p)
}

// Exact-parent tests exercise the existing atomic journal CAS, not a provider
// permission, filesystem durability or a native installed capability.
type exactParentCountingProvider struct {
	*fakeProvider
	supports int
}

func (p *exactParentCountingProvider) Supports(c context.Context, b task.Binding) (task.Capabilities, error) {
	p.supports++
	return p.fakeProvider.Supports(c, b)
}

func TestContinueExactRejectsDifferentParentBeforeAnyProviderWork(t *testing.T) {
	for _, parent := range []string{"", "bad\x00parent", "foreign-dispatch", "stale-dispatch"} {
		t.Run(parent, func(t *testing.T) {
			_, j, a, f := setup(task.Codex)
			p := &exactParentCountingProvider{fakeProvider: f}
			s := newService(j, a, p)
			create(t, s, task.Codex)
			complete(t, s)
			before, _ := j.FindTask(ctx, "task-1")
			supports := p.supports
			_, err := s.ContinueExact(ctx, continueCommand{"next", "task-1", "next", parent})
			want := domain.ErrIdentity
			if !task.ID(parent) {
				want = domain.ErrInvalid
			}
			if !errors.Is(err, want) {
				t.Fatal(err, want)
			}
			after, _ := j.FindTask(ctx, "task-1")
			op, _ := j.FindOperation(ctx, "next")
			if *after != *before || op != nil || p.supports != supports || f.calls != 1 || f.reads != 1 {
				t.Fatal("rejected parent changed task, journal or provider")
			}
		})
	}
}

func TestContinueExactBindsRequestedParentInReplay(t *testing.T) {
	s, j, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	s = s.following(t, 2)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	req := continueCommand{"follow-up", "task-1", "next", "create-1"}
	out, err := s.ContinueExact(ctx, req)
	if err != nil || out.Receipt.State != task.Known || out.Receipt.Reference != reference(task.Codex, "turn-2") {
		t.Fatal(out, err)
	}
	op, _ := j.FindOperation(ctx, req.OperationID)
	if op.Intent.Expected != reference(task.Codex, "turn-1") || op.Intent.Binding != binding(task.Codex) || op.Intent.OperationID == req.ExpectedDispatchID {
		t.Fatal("requested parent/provider identity was substituted", op)
	}
	clean := op.Intent
	clean.Digest = ""
	if op.Intent.Digest == task.Fingerprint(clean, req.Message, "") {
		t.Fatal("exact guard absent from durable fingerprint")
	}
	if replay, err := s.ContinueExact(ctx, req); err != nil || *replay != *out {
		t.Fatal(replay, err)
	}
	changed := req
	changed.ExpectedDispatchID = "follow-up"
	if _, err := s.ContinueExact(ctx, changed); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if err := s.unguarded(ctx, command{req.OperationID, req.TaskID, req.Message, task.Continue}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("unguarded replay bypassed guard", err)
	}
	if f.calls != 2 {
		t.Fatal("replay dispatched", f.calls)
	}
}

type exactParentBarrierProvider struct {
	*fakeProvider
	entered chan struct{}
	release chan struct{}
}

func (p *exactParentBarrierProvider) Supports(c context.Context, b task.Binding) (task.Capabilities, error) {
	close(p.entered)
	<-p.release
	return p.fakeProvider.Supports(c, b)
}

func TestContinueExactSnapshotCASPreventsParentSubstitution(t *testing.T) {
	winner, j, a, f := setup(task.Codex)
	create(t, winner, task.Codex)
	complete(t, winner)
	winner = winner.following(t, 2)
	blocked := &exactParentBarrierProvider{
		fakeProvider: &fakeProvider{
			caps: f.caps,
			receipt: task.Receipt{
				State:     task.Known,
				Reference: reference(task.Codex, "turn-3"),
				Lifecycle: task.Running,
			},
		},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	loser := newServiceAt(j, a, blocked, 3)
	done := make(chan error, 1)
	go func() {
		_, err := loser.ContinueExact(ctx, continueCommand{"loser", "task-1", "next", "create-1"})
		done <- err
	}()
	await(t, blocked.entered)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	if _, err := winner.ContinueExact(ctx, continueCommand{"winner", "task-1", "winner", "create-1"}); err != nil {
		t.Fatal(err)
	}
	f.observation.Reference = f.receipt.Reference
	complete(t, winner)
	before, _ := j.FindTask(ctx, "task-1")
	close(blocked.release)
	if err := awaitError(t, done); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("changed snapshot accepted", err)
	}
	after, _ := j.FindTask(ctx, "task-1")
	op, _ := j.FindOperation(ctx, "loser")
	if blocked.calls != 0 || f.calls != 2 || op != nil || *after != *before || after.Task.DispatchID() != "winner" {
		t.Fatal("CAS substituted the later completed parent or sent an effect")
	}
}

func TestContinueExactLostAcknowledgementsNeverReplayEffects(t *testing.T) {
	for _, window := range []string{"admit", "provider", "progress", "finish", "rejected"} {
		t.Run(window, func(t *testing.T) {
			s, j, _, f := setup(task.Codex)
			create(t, s, task.Codex)
			complete(t, s)
			s = s.following(t, 2)
			f.receipt.Reference = reference(task.Codex, "turn-2")
			switch window {
			case "admit":
				j.failAdmit = true
			case "provider":
				f.progress = []task.Reference{f.receipt.Reference}
				f.dispatchErr = errors.New("lost provider acknowledgement")
			case "progress":
				f.progress = []task.Reference{f.receipt.Reference}
				j.failProgress = true
			case "finish":
				j.failFinish = true
			case "rejected":
				f.receipt = task.Receipt{
					State: task.Rejected,
					Code:  "PROVIDER_REFUSED",
				}
			}
			req := continueCommand{"follow-up", "task-1", "next", "create-1"}
			first, err := s.ContinueExact(ctx, req)
			if window == "admit" {
				if !errors.Is(err, domain.ErrUnknown) {
					t.Fatal(first, err)
				}
			} else if err != nil || first.Receipt.State != task.Uncertain && window != "rejected" || window == "rejected" && first.Receipt.State != task.Rejected {
				t.Fatal(first, err)
			}
			calls := f.calls
			replay, err := s.ContinueExact(ctx, req)
			if err != nil {
				t.Fatal(replay, err)
			}
			// A lost Finish ACK is known only because this fixture actually retained
			// a settled receipt. Other uncertain windows remain pending/unknown.
			want := task.Uncertain
			if window == "finish" {
				want = task.Known
			}
			if window == "rejected" {
				want = task.Rejected
			}
			if replay.Receipt.State != want || f.calls != calls {
				t.Fatal(replay, f.calls, calls)
			}
			changed := req
			changed.ExpectedDispatchID = "foreign"
			if _, err := s.ContinueExact(ctx, changed); !errors.Is(err, domain.ErrConflict) {
				t.Fatal(err)
			}
			if err := s.unguarded(ctx, command{req.OperationID, req.TaskID, req.Message, task.Continue}); !errors.Is(err, domain.ErrConflict) {
				t.Fatal(err)
			}
			if f.calls != calls {
				t.Fatal("uncertain/rejected operation replayed")
			}
		})
	}
}

func TestContinueExactConcurrentSameOperationHasOneEffect(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	s = s.following(t, 2)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	req := continueCommand{"follow-up", "task-1", "next", "create-1"}
	start := make(chan struct{})
	done := make(chan error, 2)
	for n := 0; n < 2; n++ {
		go func() { <-start; _, err := s.ContinueExact(ctx, req); done <- err }()
	}
	close(start)
	for n := 0; n < 2; n++ {
		if err := awaitError(t, done); err != nil && !errors.Is(err, domain.ErrUnknown) && !errors.Is(err, domain.ErrIdentity) {
			t.Fatal(err)
		}
	}
	if f.calls != 2 {
		t.Fatal("concurrent replay sent duplicate effect", f.calls)
	}
}

// legacyIntent holds the members of an operation published before clients and
// exact dispatches were named, in their order.
type legacyIntent struct {
	Admission   legacyAdmission
	OperationID string
	TaskID      string
	Digest      string
	Action      task.Action
	Binding     task.Binding
	Parent      task.Parent
	Expected    task.Reference
}

type legacyAdmission struct {
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     uint64
	ParticipantID string
	TurnID        string
}

func TestLegacyContinueDigestAndPositionalCallersRemainCompatible(t *testing.T) {
	s, j, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	s = s.following(t, 2)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	req := command{"follow-up", "task-1", "next", task.Continue}
	if _, err := s.legacy(t, req); err != nil {
		t.Fatal(err)
	}
	op, _ := j.FindOperation(ctx, req.OperationID)
	old := op.Intent
	bytes, err := json.Marshal(struct {
		Intent  legacyIntent
		Message string
	}{
		Intent: legacyIntent{
			Admission: legacyAdmission{
				OwnerID:       old.Admission.OwnerID,
				SessionID:     old.Admission.SessionID,
				TaskID:        old.Admission.TaskID,
				TaskEpoch:     old.Admission.TaskEpoch,
				ParticipantID: old.Admission.ParticipantID,
				TurnID:        old.Admission.TurnID,
			},
			OperationID: old.OperationID,
			TaskID:      old.TaskID,
			Action:      old.Action,
			Binding:     old.Binding,
			Parent:      old.Parent,
			Expected:    old.Expected,
		},
		Message: req.Message,
	})
	if err != nil || sum(bytes) != op.Intent.Digest {
		t.Fatal("legacy canonical digest changed", err)
	}
	if err := s.unguarded(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ContinueExact(ctx, continueCommand{req.OperationID, req.TaskID, req.Message, "create-1"}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("legacy operation upgraded implicitly", err)
	}
	if f.calls != 2 {
		t.Fatal(f.calls)
	}
}

func TestMessageExactRefusesStaleDispatchBeforeProviderOrPublication(t *testing.T) {
	for _, dispatch := range []string{"", "bad\x00dispatch", "foreign", "stale"} {
		t.Run(dispatch, func(t *testing.T) {
			_, j, a, f := setup(task.Codex)
			p := &exactParentCountingProvider{fakeProvider: f}
			s := newService(j, a, p)
			create(t, s, task.Codex)
			before, _ := j.FindTask(ctx, "task-1")
			supports := p.supports
			_, err := s.MessageExact(ctx, messageCommand{"steer", "task-1", "adjust", dispatch})
			want := domain.ErrIdentity
			if !task.ID(dispatch) {
				want = domain.ErrInvalid
			}
			after, _ := j.FindTask(ctx, "task-1")
			op, _ := j.FindOperation(ctx, "steer")
			if !errors.Is(err, want) || *after != *before || op != nil || p.supports != supports || f.calls != 1 || f.reads != 0 {
				t.Fatal("stale dispatch reached effect or changed journal", err, op)
			}
		})
	}
}

func TestMessageExactBindsDispatchInKnownUnknownAndRefusedReplay(t *testing.T) {
	for _, mode := range []string{"known", "unknown", "refused"} {
		t.Run(mode, func(t *testing.T) {
			s, j, _, f := setup(task.Codex)
			create(t, s, task.Codex)
			want := task.Known
			if mode == "unknown" {
				f.dispatchErr = errors.New("controlled lost steer ACK")
				want = task.Uncertain
			} else if mode == "refused" {
				f.receipt = task.Receipt{
					State: task.Rejected,
					Code:  "PROVIDER_REFUSED",
				}
				want = task.Rejected
			}
			req := messageCommand{"steer", "task-1", "adjust", "create-1"}
			out, err := s.MessageExact(ctx, req)
			if err != nil || out.Receipt.State != want {
				t.Fatal(out, err)
			}
			if replay, err := s.MessageExact(ctx, req); err != nil || *replay != *out {
				t.Fatal("receipt replay changed", replay, err)
			}
			changed := req
			changed.ExpectedDispatchID = "steer"
			if _, err := s.MessageExact(ctx, changed); !errors.Is(err, domain.ErrConflict) {
				t.Fatal("changed dispatch bypassed fingerprint", err)
			}
			if err := s.unguarded(ctx, command{req.OperationID, req.TaskID, req.Message, task.Message}); !errors.Is(err, domain.ErrConflict) {
				t.Fatal("legacy replay bypassed exact fingerprint", err)
			}
			snapshot, _ := j.FindTask(ctx, "task-1")
			op, _ := j.FindOperation(ctx, "steer")
			if f.calls != 2 || f.reads != 0 || op.Intent.Action != task.Message || op.Intent.Expected != reference(task.Codex, "turn-1") || snapshot.Task.DispatchID() != "create-1" || snapshot.Task.Reference() != reference(task.Codex, "turn-1") || snapshot.Task.Lifecycle() != task.Running {
				t.Fatal("message replaced running dispatch or repeated effect", op, snapshot)
			}
			if mode == "unknown" && (snapshot.Pending != "steer" || op.Settled) {
				t.Fatal("UNKNOWN was settled", snapshot, op)
			}
		})
	}
}

func TestMessageExactSnapshotCASBlocksCompletionAndNewDispatchWhileWaiting(t *testing.T) {
	winner, j, a, f := setup(task.Codex)
	create(t, winner, task.Codex)
	blocked := &exactParentBarrierProvider{
		fakeProvider: &fakeProvider{
			caps:    f.caps,
			receipt: f.receipt,
		},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	loser := newService(j, a, blocked)
	done := make(chan error, 1)
	go func() {
		_, err := loser.MessageExact(ctx, messageCommand{"stale-steer", "task-1", "adjust", "create-1"})
		done <- err
	}()
	await(t, blocked.entered)
	complete(t, winner)
	winner = winner.following(t, 2)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	if _, err := winner.ContinueExact(ctx, continueCommand{"follow-up", "task-1", "next", "create-1"}); err != nil {
		t.Fatal(err)
	}
	before, _ := j.FindTask(ctx, "task-1")
	close(blocked.release)
	if err := awaitError(t, done); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("stale snapshot was admitted", err)
	}
	after, _ := j.FindTask(ctx, "task-1")
	op, _ := j.FindOperation(ctx, "stale-steer")
	if blocked.calls != 0 || op != nil || *before != *after || after.Task.DispatchID() != "follow-up" {
		t.Fatal("steer substituted newly active turn", op, after)
	}
}

func TestExactCancelSnapshotCASRejectsCompletionAndSuccessor(t *testing.T) {
	winner, j, a, p := setup(task.Codex)
	create(t, winner, task.Codex)
	blocked := &exactParentBarrierProvider{
		fakeProvider: &fakeProvider{
			caps:    p.caps,
			receipt: p.receipt,
		},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	loser := newService(j, a, blocked)
	done := make(chan error, 1)
	go func() {
		_, err := loser.CancelExact(ctx, cancelCommand{"old-cancel", "task-1", "create-1", reference(task.Codex, "turn-1"), ""})
		done <- err
	}()
	await(t, blocked.entered)
	complete(t, winner)
	winner = winner.following(t, 2)
	p.receipt.Reference = reference(task.Codex, "turn-2")
	if _, err := winner.ContinueExact(ctx, continueCommand{"successor", "task-1", "next", "create-1"}); err != nil {
		t.Fatal(err)
	}
	before, _ := j.FindTask(ctx, "task-1")
	close(blocked.release)
	if err := awaitError(t, done); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("old snapshot was admitted", err)
	}
	after, _ := j.FindTask(ctx, "task-1")
	op, _ := j.FindOperation(ctx, "old-cancel")
	if *after != *before || op != nil || blocked.calls != 0 || p.calls != 2 {
		t.Fatal("CAS substituted successor", after, op)
	}
}

func TestAFailedReadSaysOnlyThatNothingWasFoundOrKnown(t *testing.T) {
	if classifiedRead(domain.ErrNotFound) != domain.ErrNotFound || classifiedRead(errors.New("disk")) != domain.ErrUnknown {
		t.Fatal("read classification")
	}
}
