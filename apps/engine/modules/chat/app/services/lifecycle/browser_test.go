package lifecycle

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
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

// The freeze is what the runtime's close asks of this owner: it succeeds where
// nothing is left that had to be written and was not.
func closes(s *Service) error {
	_, err := s.FreezeAdmissions(context.Background(), FreezeAdmissionsCommand{})
	return err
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
			if !errors.Is(err, Unsettled) || j.writes[len(j.writes)-1].Entry.Kind != last || r.calls != 0 || len(b.sent) != 0 {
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
			if !saved && (err == nil || !errors.Is(closes(s), Unsettled)) {
				t.Fatal("an unconfirmed write closes without a fault:", err)
			}
		})
	}
}

// No browser was given the preparation: the turn has ended, durably and without
// an unknown, its slot serves the next one, and the owner retires.
func TestAPreparationThatWasNotHandedOutEndsItsTurn(t *testing.T) {
	s, b, j, _ := durableConversationOwner(t)
	ctx := context.Background()
	c, err := createOn(s, ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	b.unsent = "prepare"
	out, err := s.PrepareNext(ctx, PrepareNextCommand{DeadlineMillis: 100})
	if err != Unavailable || out == nil || out.Withdrawn != c.handle.fixed {
		t.Fatal(out, err)
	}
	view := queueView(t, s, c)
	if view.Phase != turn.Cancelled || view.Reserved || view.Result.Code != "NOT_DISPATCHED" || s.unknown || s.pending != nil {
		t.Fatal(view, s.unknown)
	}
	if last := j.writes[len(j.writes)-1].Entry; last.Kind != "cancel" || last.After != view || last.Before.Reserved || j.writes[len(j.writes)-1].Revision != j.writes[len(j.writes)-2].Revision {
		t.Fatal("not settled durably", last)
	}
	// It is not sent later, by a repeat of its creation or of its Send.
	if err := c.Send(ctx, 100); err == nil {
		t.Fatal("an ended turn was sent")
	}
	if _, err := createOn(s, ctx, input("1")); err != Unavailable {
		t.Fatal("the creation is not refused", err)
	}
	result, err := c.Result(ctx)
	if err != nil || result.Complete || result.Code != "NOT_DISPATCHED" {
		t.Fatal(result, err)
	}
	b.unsent = ""
	if _, err := createOn(s, ctx, input("2")); err != nil {
		t.Fatal(err)
	}
	if next, err := prepareOn(s, ctx, 100); err != nil || next.Lease.Identity.TaskID != "task-2" || next.Lease.SlotOrdinal != 1 {
		t.Fatal(next, err)
	}
	if len(b.prepares) != 2 || len(b.sent) != 0 {
		t.Fatal(len(b.prepares), len(b.sent))
	}
}

func TestAnOwnerWithOnlyUnsentTurnsRetires(t *testing.T) {
	for _, name := range []string{"queued", "refused", "acknowledged"} {
		t.Run(name, func(t *testing.T) {
			s, b, _, _ := durableConversationOwner(t)
			ctx := context.Background()
			c, err := createOn(s, ctx, input("1"))
			if err != nil {
				t.Fatal(err)
			}
			if name != "queued" {
				b.unsent = "prepare"
				if _, err := s.PrepareNext(ctx, PrepareNextCommand{DeadlineMillis: 100}); err != Unavailable {
					t.Fatal(err)
				}
			}
			if name == "acknowledged" {
				if err := c.Acknowledge(ctx, c.handle.fixed.OperationID); err != nil {
					t.Fatal(err)
				}
			}
			proof, err := retired(s, ctx)
			if err != nil {
				t.Fatal("work without an effect blocked retirement", err)
			}
			if turns := receiptOf(t, proof).Write.Turns; len(turns) != 1 || turns[0].Snapshot.Result.Code != "NOT_DISPATCHED" {
				t.Fatal(turns)
			}
		})
	}
}

// A refusal to write the end of the turn leaves it unknown, like any other.
func TestAnUnconfirmedEndOfAnUnsentTurnStaysUnknown(t *testing.T) {
	s, b, j, _ := durableConversationOwner(t)
	if _, err := createOn(s, context.Background(), input("1")); err != nil {
		t.Fatal(err)
	}
	b.unsent = "prepare"
	j.hook = func(w repo.JournalWrite) {
		if w.Entry.Kind == "cancel" {
			j.fault = "error"
		}
	}
	if out, err := s.PrepareNext(context.Background(), PrepareNextCommand{DeadlineMillis: 100}); out != nil || !errors.Is(err, Unsettled) || !s.unknown {
		t.Fatal(out, err, s.unknown)
	}
}

func TestAMessageThatWasNotHandedOutIsSettledAsNotSent(t *testing.T) {
	for _, step := range []string{"verify-send", "send"} {
		s, b, _, _ := durableConversationOwner(t)
		ctx := context.Background()
		c, _ := createPrepared(t, s)
		b.unsent = step
		if err := c.Send(ctx, 100); err != Unavailable {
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

func TestAReadThatWasNotHandedOutChangesNothing(t *testing.T) {
	s, b, j, _ := durableConversationOwner(t)
	ctx := context.Background()
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	before := j.count()
	b.unsent = "observe"
	if err := c.Observe(ctx, 100); err != Unavailable || j.count() != before || s.unknown {
		t.Fatal(err, s.unknown)
	}
	b.unsent = ""
	observeOK(t, c)
}

// handingGate lets another goroutine read after every release by the writer.
type handingGate struct {
	domainowner.Gate
	reading  atomic.Bool
	ask, had chan struct{}
}

func (g *handingGate) Unlock() {
	g.Gate.Unlock()
	if !g.reading.Load() {
		g.ask <- struct{}{}
		<-g.had
	}
}

// Whoever reads while a preparation is withdrawn is told Busy, or has the end of
// the turn together with its frame.
func TestAnUnsentTurnEndsTogetherWithItsFrame(t *testing.T) {
	s, b, _, _ := durableConversationOwner(t)
	ctx := context.Background()
	c, err := createOn(s, ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	b.unsent = "prepare"
	g := &handingGate{Gate: s.deps.Gate, ask: make(chan struct{}), had: make(chan struct{})}
	s.deps.Gate = g
	busy, ended := 0, 0
	read := func() {
		g.reading.Store(true)
		defer g.reading.Store(false)
		var state domainconversation.State
		stateErr := c.WithConversation(ctx, func(v domainconversation.State) error { state = v; return nil })
		result, resultErr := c.Result(ctx)
		frames, framesErr := c.Events(ctx, 0)
		if stateErr == Busy && resultErr == Busy && framesErr == Busy {
			busy++
			return
		}
		ended++
		if stateErr != nil || resultErr != nil || framesErr != nil || !state.HasResult || !state.Unsent || result.Code != "NOT_DISPATCHED" {
			t.Error("neither busy nor ended", state, stateErr, resultErr, framesErr)
		} else if len(frames) == 0 || frames[len(frames)-1].Kind != stream.Terminal {
			t.Error("the turn has ended without its frame", frames)
		}
	}
	reader := make(chan struct{})
	go func() {
		defer close(reader)
		for range g.ask {
			read()
			g.had <- struct{}{}
		}
	}()
	_, err = s.PrepareNext(ctx, PrepareNextCommand{DeadlineMillis: 100})
	close(g.ask)
	<-reader
	if err != Unavailable || busy == 0 || ended == 0 || c.handle.prompt != "" {
		t.Fatal(err, busy, ended)
	}
}

// Without its frame the end of the turn is neither written nor shown.
func TestAnUnsentTurnWithoutAFrameStaysUnknown(t *testing.T) {
	s, b, j, _ := durableConversationOwner(t)
	ctx := context.Background()
	c, err := createOn(s, ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	// A buffer that has its terminal frame takes no other.
	if err := failureFrames(c.handle, "FIXTURE", c.handle.frames); err != nil {
		t.Fatal(err)
	}
	b.unsent = "prepare"
	if out, err := s.PrepareNext(ctx, PrepareNextCommand{DeadlineMillis: 100}); out != nil || err != Unsettled || !s.unknown {
		t.Fatal(out, err, s.unknown)
	}
	if last := j.writes[len(j.writes)-1].Entry; last.Kind != "reserve" || queueView(t, s, c).HasResult {
		t.Fatal("an end without its frame", last)
	}
}
