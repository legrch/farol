package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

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
			if _, err := applyOn(s, context.Background(), h, release(binding.Reservation)); !errors.Is(err, turn.Unsettled) {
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

// Before the Send was asked nothing is settled, nothing more is written and the
// owner has no fault.
func TestAPageThatIsGoneBeforeTheSendLeavesTheIntentPending(t *testing.T) {
	for _, wait := range []string{"prepare", "verify-send"} {
		t.Run(wait, func(t *testing.T) {
			s, b, j, r := conversationOwner(t)
			c, err := createOn(s, context.Background(), input("1"))
			if err != nil {
				t.Fatal(err)
			}
			last := "reserve"
			if wait == "prepare" {
				b.gone = wait
				_, err = prepareOn(s, context.Background(), 100)
			} else {
				if _, err := prepareOn(s, context.Background(), 100); err != nil {
					t.Fatal(err)
				}
				b.gone, last = wait, "dispatch"
				err = c.Send(context.Background(), 100)
			}
			if !errors.Is(err, domainlifecycle.Unsettled) || string(j.writes[len(j.writes)-1].Entry.Kind) != last || r.calls != 0 || len(b.sent) != 0 {
				t.Fatal(err, j.writes[len(j.writes)-1].Entry.Kind, r.calls, len(b.sent))
			}
			if err := closes(s); err != nil {
				t.Fatal("the close has a fault:", err)
			}
			writes := j.count()
			if _, err := admitOn(s, context.Background(), route("other"), intentDigest); err == nil || j.count() != writes {
				t.Fatal("written beside a pending intent:", err)
			}
		})
	}
}

// From the Send on the outcome is unknown and is written so. Where that write
// is not confirmed the owner stays at fault.
func TestAPageThatIsGoneDuringTheSendWritesItAsUnknown(t *testing.T) {
	for name, saved := range map[string]bool{"saved": true, "the save fails": false} {
		t.Run(name, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.gone = "send"
			j.hook = func(w repo.JournalWrite) {
				if !saved && w.Entry.Kind == "send-settled" {
					j.fault = "error"
				}
			}
			err := c.Send(context.Background(), 100)
			written := j.writes[len(j.writes)-1].Entry
			if written.Kind != "send-settled" || written.After.Result.Outcome != turn.UnknownOutcome || written.After.Result.Code != "SEND_OUTCOME_UNKNOWN" || len(b.sent) != 1 {
				t.Fatalf("%+v after %d sends", written, len(b.sent))
			}
			if saved && (err != nil || closes(s) != nil) {
				t.Fatal("a written outcome left a fault:", err)
			}
			if !saved && (err == nil || !errors.Is(closes(s), domainlifecycle.Unsettled)) {
				t.Fatal("an unconfirmed write closes without a fault:", err)
			}
		})
	}
}

func TestAMessageThatWasNotHandedOutIsSettledAsNotSent(t *testing.T) {
	for _, step := range []string{"verify-send", "send"} {
		s, b, _, _ := durableConversationOwner(t)
		ctx := context.Background()
		c, _ := createPrepared(t, s)
		b.unsent = step
		if err := c.Send(ctx, 100); !errors.Is(err, domainlifecycle.Unavailable) {
			t.Fatal(step, err)
		}
		view := queueView(t, s, c)
		if view.Result.Outcome != turn.Failed || view.Result.Code != "SEND_NOT_SENT" || s.unknown || s.pending != nil {
			t.Fatal(step, view, s.unknown)
		}
		b.unsent = ""
		if err := c.Send(ctx, 100); err == nil {
			t.Fatal(step, "sent after it ended")
		}
		if want := map[string]int{"verify-send": 0, "send": 1}[step]; len(b.sent) != want {
			t.Fatal(step, len(b.sent))
		}
	}
}

func TestATurnThatAwaitsItsOwnerNeverSends(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	b.ownerRequired = true
	c, _ := createPrepared(t, s)
	for range 2 {
		if err := c.Send(context.Background(), 100); err == nil || len(b.verifies) != 0 || len(b.sent) != 0 {
			t.Fatal("await-owner sent", err)
		}
	}
}
