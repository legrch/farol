package admission

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestActualOwnerGateAndIndependentProjection(t *testing.T) {
	owner, bound := fixture(t)
	for n := 0; n < 2; n++ {
		calls := 0
		err := bound.WithCurrent(context.Background(), func(binding *TaskBinding) error {
			calls++
			if owner.mu.TryLock() {
				owner.mu.Unlock()
				t.Fatal("callback escaped owner gate")
			}
			if binding == nil || binding.OwnerID != owner.fixed.OwnerID || binding.TaskEpoch != 9 || binding.ParticipantID != "fixture-participant" {
				t.Fatal("owning admission was not preserved", binding)
			}
			binding.ParticipantID = "consumer-mutation"
			binding.TaskEpoch++
			return nil
		})
		if err != nil || calls != 1 {
			t.Fatal("callback protocol", err, calls)
		}
	}
}

func TestBodyAndProviderCorrelationCannotCreateCurrentAdmission(t *testing.T) {
	owner, bound := fixture(t)
	// The static Binding remains valid, but the actual owner has no admission.
	owner.current = nil
	calls := 0
	if err := bound.WithCurrent(context.Background(), func(binding *TaskBinding) error {
		calls++
		if binding != nil {
			t.Fatal("correlation became positive admission")
		}
		return nil
	}); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	// There are no request-body or latest-task parameters in this reader API.
}

func TestPendingUnknownAndCorruptedOwnerStatesNeverExposePositive(t *testing.T) {
	tests := []struct {
		name   string
		change func(*capabilityport.CurrentTurn)
		want   Code
	}{
		{"pending journal", func(v *capabilityport.CurrentTurn) { v.Persistence = capabilityport.PendingCommit }, Unsettled},
		{"unknown journal", func(v *capabilityport.CurrentTurn) { v.Persistence = capabilityport.UnknownCommit }, Unsettled},
		{"invalid journal status", func(v *capabilityport.CurrentTurn) { v.Persistence = "cached" }, Unsettled},
		{"wrong epoch", func(v *capabilityport.CurrentTurn) { v.Binding.TaskEpoch++ }, Mismatch},
		{"wrong participant", func(v *capabilityport.CurrentTurn) { v.Binding.ParticipantID = "other-participant" }, Mismatch},
		{"wrong task", func(v *capabilityport.CurrentTurn) { v.Binding.TaskID = "other-task" }, Mismatch},
		{"wrong owner", func(v *capabilityport.CurrentTurn) { v.Binding.OwnerID = "other-owner" }, Mismatch},
		{"wrong backend", func(v *capabilityport.CurrentTurn) { v.Binding.BackendGeneration = "other-backend" }, Mismatch},
		{"wrong turn", func(v *capabilityport.CurrentTurn) { v.Turn.Identity.TurnID = "other-turn" }, Mismatch},
		{"wrong turn generation", func(v *capabilityport.CurrentTurn) { v.Turn.Identity.Generation++ }, Mismatch},
		{"unknown effect", func(v *capabilityport.CurrentTurn) { v.Turn.Phase = turn.Unknown }, Unsettled},
		{"result in active phase", func(v *capabilityport.CurrentTurn) { v.Turn.HasResult = true }, Invalid},
		{"terminal without result", func(v *capabilityport.CurrentTurn) { v.Turn.Phase = turn.Delivered }, Invalid},
		{"invalid phase", func(v *capabilityport.CurrentTurn) { v.Turn.Phase = "provider-ready" }, Invalid},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			owner, bound := fixture(t)
			test.change(owner.current)
			calls := 0
			err := bound.WithCurrent(context.Background(), func(*TaskBinding) error { calls++; return nil })
			if !errors.Is(err, test.want) || calls != 0 {
				t.Fatal("stale positive admission", err, calls)
			}
		})
	}
}

func TestCompletionAndUnknownUseExistingTurnLifecycle(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "known cancel",
			true:  "lost send",
		}[unknown], func(t *testing.T) {
			owner, bound := fixture(t)
			id := owner.fixed.Identity()
			var view turn.Snapshot
			var err error
			if unknown {
				if _, err := owner.queue.Enqueue(id); err != nil {
					t.Fatal(err)
				}
				reservation, err := owner.queue.Reserve()
				if err != nil {
					t.Fatal(err)
				}
				prepared, err := owner.queue.Bind(reservation, turn.Document{
					ViewID:             "fixture-view",
					ViewGeneration:     1,
					DocumentGeneration: 1,
					ConversationID:     "fixture-conversation",
				})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := owner.queue.Dispatch(prepared.Binding); err != nil {
					t.Fatal(err)
				}
				view, err = owner.queue.Finish(prepared.Binding, turn.Result{
					ID:      "fixture-result",
					Outcome: turn.UnknownOutcome,
					Code:    "SEND_REPLY_LOST",
				})
			} else {
				view, err = owner.queue.Cancel(id, "fixture-result")
			}
			if err != nil {
				t.Fatal(err)
			}
			owner.current.Turn = view
			calls := 0
			err = bound.WithCurrent(context.Background(), func(binding *TaskBinding) error {
				calls++
				if binding != nil {
					t.Fatal("terminal turn retained current admission")
				}
				return nil
			})
			if unknown {
				if !errors.Is(err, Unsettled) || calls != 0 {
					t.Fatal(err, calls)
				}
			} else if err != nil || calls != 1 {
				t.Fatal(err, calls)
			}
		})
	}
}

func TestRevocationIsSerializedWithEntireCallback(t *testing.T) {
	owner, bound := fixture(t)
	entered, release, readDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		readDone <- bound.WithCurrent(context.Background(), func(binding *TaskBinding) error {
			if binding == nil {
				return errors.New("fixture admission absent")
			}
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	if owner.mu.TryLock() {
		owner.mu.Unlock()
		t.Fatal("completion could overtake inspection")
	}
	attempted, revoked := make(chan struct{}), make(chan struct{})
	go func() {
		close(attempted)
		owner.mu.Lock()
		owner.current = nil
		owner.mu.Unlock()
		// Any separate Computer update would happen here, outside the Chat gate.
		close(revoked)
	}()
	<-attempted
	close(release)
	if err := <-readDone; err != nil {
		t.Fatal(err)
	}
	<-revoked
	if err := bound.WithCurrent(context.Background(), func(binding *TaskBinding) error {
		if binding != nil {
			t.Fatal("revoked owner retained positive admission")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerAndCallbackFailureProtocol(t *testing.T) {
	for _, count := range []int{0, 2} {
		owner, bound := fixture(t)
		owner.callbacks = count
		calls := 0
		err := bound.WithCurrent(context.Background(), func(*TaskBinding) error { calls++; return nil })
		if !errors.Is(err, Unavailable) || calls > 1 {
			t.Fatal("broken owner accepted", err, calls)
		}
	}
	owner, bound := fixture(t)
	owner.before = errors.New("private fixture journal detail")
	if err := bound.WithCurrent(context.Background(), func(*TaskBinding) error { t.Fatal("failed owner inspected"); return nil }); !errors.Is(err, Unavailable) {
		t.Fatal(err)
	}
	owner.before, owner.ignore = nil, true
	consumer := errors.New("consumer policy rejection")
	if err := bound.WithCurrent(context.Background(), func(*TaskBinding) error { return consumer }); !errors.Is(err, consumer) {
		t.Fatal("owner swallowed consumer rejection", err)
	}
}

// This is an injected application projection over actual pure Queue transitions,
// not a provider/journal fixture. A result withdraws membership independently of
// browser disposal, delivery acknowledgement and eventual slot reuse.
func TestCurrentAdmissionTracksExistingLifecycleWithoutASecondEngine(t *testing.T) {
	owner, bound := fixture(t)
	id := owner.fixed.Identity()
	check := func(view turn.Snapshot, err error, want turn.Phase, present bool) {
		t.Helper()
		if err != nil || view.Phase != want {
			t.Fatal("queue transition", err, view.Phase, want)
		}
		owner.current.Turn = view
		calls := 0
		err = bound.WithCurrent(context.Background(), func(binding *TaskBinding) error {
			calls++
			if (binding != nil) != present {
				t.Fatal("current membership", want, binding)
			}
			if binding != nil && (binding.TaskEpoch != owner.fixed.TaskEpoch || binding.ParticipantID != owner.fixed.ParticipantID) {
				t.Fatal("membership identity changed with provider lifecycle", binding)
			}
			return nil
		})
		if err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
	}
	view, err := owner.queue.Enqueue(id)
	check(view, err, turn.Pending, true)
	reservation, err := owner.queue.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := owner.queue.Bind(reservation, turn.Document{
		ViewID:             "fixture-view",
		ViewGeneration:     1,
		DocumentGeneration: 1,
		ConversationID:     "fixture-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = owner.queue.Dispatch(prepared.Binding)
	check(view, err, turn.Running, true)
	view, err = owner.queue.Accept(prepared.Binding)
	check(view, err, turn.Running, true)
	view, err = owner.queue.AwaitOwner(prepared.Binding)
	check(view, err, turn.AwaitingOwner, true)
	view, err = owner.queue.Resume(prepared.Binding)
	check(view, err, turn.Running, true)
	view, err = owner.queue.Delta(prepared.Binding, 1)
	check(view, err, turn.Running, true)
	view, err = owner.queue.Finish(prepared.Binding, turn.Result{
		ID:      "fixture-result",
		Outcome: turn.Completed,
		Code:    "COMPLETED",
	})
	check(view, err, turn.ResultReady, false)
	if view.DeliveryAcknowledged || view.LifecycleSettled {
		t.Fatal("fixture accidentally proved slot reuse")
	}
	view, err = owner.queue.Acknowledge(id, "fixture-result")
	check(view, err, turn.Delivered, false)
}

func TestEntryAndReturnCannotHideCancellationOrOwnerFailure(t *testing.T) {
	owner, bound := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	owner.enter = cancel
	if err := bound.WithCurrent(ctx, func(*TaskBinding) error {
		t.Fatal("owner entry cancellation reached inspection")
		return nil
	}); !errors.Is(err, Cancelled) {
		t.Fatal(err)
	}

	owner, bound = fixture(t)
	ctx, cancel = context.WithCancel(context.Background())
	if err := bound.WithCurrent(ctx, func(*TaskBinding) error {
		cancel()
		return nil
	}); !errors.Is(err, Cancelled) {
		t.Fatal("cancelled final disclosure accepted", err)
	}

	owner, bound = fixture(t)
	owner.after = errors.New("private owner diagnostic after inspection")
	if err := bound.WithCurrent(context.Background(), func(*TaskBinding) error { return nil }); !errors.Is(err, Unavailable) {
		t.Fatal("owner return failure was treated as success", err)
	}
}
