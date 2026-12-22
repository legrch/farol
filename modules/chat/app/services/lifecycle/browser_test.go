package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

func TestBadPrepareLeavesReservationFencedWithoutRepeat(t *testing.T) {
	for _, fault := range []string{"error", "nil", "lease", "document", "sign-in", "invalid"} {
		t.Run(fault, func(t *testing.T) {
			s, j, b, _ := owner(t)
			h := admit(t, s, "1")
			applyOK(t, s, h, Change{Action: Enqueue})
			b.prepareFault = fault
			if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, Unsettled) {
				t.Fatal(err)
			}
			expectUnavailable(t, h)
			writes := j.count()
			if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, Unsettled) || j.count() != writes {
				t.Fatal("prepare retried", err)
			}
			if p, _ := b.counts(); p != 1 {
				t.Fatal("effect replayed")
			}
		})
	}
}

func TestLostOrCrossedSendReplyIsStickyUnknownAndNeverResent(t *testing.T) {
	for _, fault := range []string{"error", "nil", "binding", "unknown", "invalid"} {
		t.Run(fault, func(t *testing.T) {
			s, j, b, _ := owner(t)
			h := admit(t, s, "1")
			binding := prepared(t, s, h)
			b.sendFault = fault
			view, err := sendOn(s, context.Background(), h, "private prompt", 1000, "unknown-result")
			if err != nil || view.Phase != turn.Unknown || view.Result.Outcome != turn.UnknownOutcome || !view.SendIntent {
				t.Fatal(view, err)
			}
			expectUnavailable(t, h)
			writes := j.count()
			if _, err := sendOn(s, context.Background(), h, "private prompt", 1000, "unknown-result"); !errors.Is(err, turn.Transition) {
				t.Fatal("retry allowed", err)
			}
			if _, err := applyOn(s, context.Background(), h, Change{Action: Release, Reservation: binding.Reservation}); !errors.Is(err, turn.Unsettled) {
				t.Fatal(err)
			}
			if j.count() != writes {
				t.Fatal("retry wrote journal")
			}
			if _, sends := b.counts(); sends != 1 {
				t.Fatal("repeated native Send")
			}
		})
	}
}

func TestKnownNotSentRetainsFailureRatherThanInferringAcceptance(t *testing.T) {
	s, _, b, r := owner(t)
	h := admit(t, s, "1")
	prepared(t, s, h)
	b.sendFault = "not-sent"
	view, err := sendOn(s, context.Background(), h, "private prompt", 1000, "failure-result")
	if err != nil || view.Phase != turn.ResultReady || view.Result.Outcome != turn.Failed || r.calls != 1 {
		t.Fatal(view, err)
	}
	expectCurrent(t, h, false)
}

func TestRevokeDuringBrowserEffectRejectsLateSuccess(t *testing.T) {
	for _, operation := range []string{"prepare", "send"} {
		t.Run(operation, func(t *testing.T) {
			s, j, b, _ := owner(t)
			h := admit(t, s, "1")
			if operation == "send" {
				prepared(t, s, h)
			} else {
				applyOK(t, s, h, Change{Action: Enqueue})
			}
			entered, release := make(chan struct{}), make(chan struct{})
			if operation == "send" {
				b.sendHook = func(client.SendRequest) { close(entered); <-release }
			} else {
				b.prepareHook = func(client.PrepareRequest) { close(entered); <-release }
			}
			done := make(chan error, 1)
			go func() {
				var err error
				if operation == "send" {
					_, err = sendOn(s, context.Background(), h, "prompt", 1000, "lost")
				} else {
					_, err = prepareOn(s, context.Background(), 1000)
				}
				done <- err
			}()
			<-entered
			writes := j.count()
			if _, err := cancelOn(s, context.Background(), h, "cancel"); !errors.Is(err, Unsettled) {
				t.Fatal(err)
			}
			close(release)
			if err := <-done; !errors.Is(err, Unsettled) {
				t.Fatal("late browser success restored current", err)
			}
			expectUnavailable(t, h)
			if j.count() != writes {
				t.Fatal("new IO after fenced effect")
			}
		})
	}
}
