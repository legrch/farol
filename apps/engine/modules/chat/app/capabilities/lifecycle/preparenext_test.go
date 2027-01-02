package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestBadPrepareLeavesReservationFencedWithoutRepeat(t *testing.T) {
	for _, fault := range []string{"error", "nil", "lease", "document", "sign-in", "invalid"} {
		t.Run(fault, func(t *testing.T) {
			s, j, b, _ := holder(t)
			h := admit(t, s, "1")
			applyOK(t, s, h, enqueue())
			b.prepareFault = fault
			if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal(err)
			}
			expectUnavailable(t, h)
			writes := j.count()
			if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, domain.ErrLifecycleUnsettled) || j.count() != writes {
				t.Fatal("prepare retried", err)
			}
			if p, _ := b.counts(); p != 1 {
				t.Fatal("effect replayed")
			}
		})
	}
}

func TestRevokeDuringBrowserEffectRejectsLateSuccess(t *testing.T) {
	for _, operation := range []string{"prepare", "send"} {
		t.Run(operation, func(t *testing.T) {
			s, j, b, _ := holder(t)
			h := admit(t, s, "1")
			if operation == "send" {
				prepared(t, s, h)
			} else {
				applyOK(t, s, h, enqueue())
			}
			entered, release := make(chan struct{}), make(chan struct{})
			if operation == "send" {
				b.sendHook = func(browser.SendCommand) { close(entered); <-release }
			} else {
				b.prepareHook = func(browser.PrepareCommand) { close(entered); <-release }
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
			if _, err := cancelOn(s, context.Background(), h, "cancel"); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal(err)
			}
			close(release)
			if err := <-done; !errors.Is(err, domain.ErrLifecycleUnsettled) {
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
func closes(s *Capability) error {
	return s.FreezeAdmissions(context.Background())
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
	out, err := s.prepareNext(ctx, 100)
	if err != domain.ErrLifecycleUnavailable || out == nil || out.Withdrawn != c.handle.fixed {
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
	if _, err := createOn(s, ctx, input("1")); err != domain.ErrLifecycleUnavailable {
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
	if next, err := prepareOn(s, ctx, 100); err != nil || next.Reservation.Identity.TaskID != "task-2" || next.Reservation.Ordinal != 1 {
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
				if _, err := s.prepareNext(ctx, 100); err != domain.ErrLifecycleUnavailable {
					t.Fatal(err)
				}
			}
			if name == "acknowledged" {
				if err := c.acknowledge(ctx, c.handle.fixed.OperationID); err != nil {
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
	j.hook = func(w repoport.JournalWrite) {
		if w.Entry.Kind == "cancel" {
			j.fault = "error"
		}
	}
	if out, err := s.prepareNext(context.Background(), 100); out != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || !s.unknown {
		t.Fatal(out, err, s.unknown)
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
	if err := c.Observe(ctx, 100); !errors.Is(err, domain.ErrLifecycleUnavailable) || j.count() != before || s.unknown {
		t.Fatal(err, s.unknown)
	}
	b.unsent = ""
	observeOK(t, c)
}

// handingGate lets another goroutine read after every release by the writer.
type handingGate struct {
	owner.Gate
	reading atomic.Bool
	ask     chan struct{}
	had     chan struct{}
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
	g := &handingGate{
		Gate: s.deps.Gate,
		ask:  make(chan struct{}),
		had:  make(chan struct{}),
	}
	s.deps.Gate = g
	busy, ended := 0, 0
	read := func() {
		g.reading.Store(true)
		defer g.reading.Store(false)
		var state conversation.State
		stateErr := c.WithConversation(ctx, func(v conversation.State) error { state = v; return nil })
		result, resultErr := c.Result(ctx)
		frames, framesErr := c.Events(ctx, 0)
		if errors.Is(stateErr, domain.ErrLifecycleBusy) && errors.Is(resultErr, domain.ErrLifecycleBusy) && errors.Is(framesErr, domain.ErrLifecycleBusy) {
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
	_, err = s.prepareNext(ctx, 100)
	close(g.ask)
	<-reader
	if !errors.Is(err, domain.ErrLifecycleUnavailable) || busy == 0 || ended == 0 || c.handle.prompt != "" {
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
	if err := c.handle.responses(c.handle.frames).Failed(c.handle.output, "FIXTURE"); err != nil {
		t.Fatal(err)
	}
	b.unsent = "prepare"
	if out, err := s.prepareNext(ctx, 100); out != nil || err != domain.ErrLifecycleUnsettled || !s.unknown {
		t.Fatal(out, err, s.unknown)
	}
	if last := j.writes[len(j.writes)-1].Entry; last.Kind != "reserve" || queueView(t, s, c).HasResult {
		t.Fatal("an end without its frame", last)
	}
}

func TestOnlyAPreparationReportsThatEveryPageIsInUse(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, ctx := s, context.Background()
	for n := 1; n <= 6; n++ {
		if _, err := c.Create(ctx, input(fmt.Sprint(n))); err != nil {
			t.Fatal(err)
		}
	}
	for range 5 {
		if _, err := c.PrepareNext(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	binding, err := c.PrepareNext(ctx, 100)
	if binding != nil || len(b.prepares) != 5 {
		t.Fatal(binding, len(b.prepares))
	}
	classedAs(t, err, domain.ErrTurnCapacity, capabilityport.ErrFull)

	// The full queue of an admission is the same code and is not classified.
	s, _, _, _ = conversationOwner(t)
	c = s
	for n := 1; err != nil && n <= 1000; n++ {
		if _, err = c.Create(ctx, input(fmt.Sprint(n))); err != nil {
			break
		}
		err = errors.New("not yet full")
	}
	classedAs(t, err, domain.ErrTurnCapacity, nil)
}

func TestWhatNoBrowserWasGivenIsNamed(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, ctx := s, context.Background()
	if _, err := c.Create(ctx, input("1")); err != nil {
		t.Fatal(err)
	}
	b.unsent = "prepare"
	binding, err := c.PrepareNext(ctx, 100)
	if binding == nil || *binding != route("1") {
		t.Fatal(binding)
	}
	classedAs(t, err, domain.ErrLifecycleUnavailable, clientport.ErrNotHandedOut)
	b.unsent = ""
	live, err := c.Create(ctx, input("2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	b.unsent = "send"
	classedAs(t, live.Send(ctx, 100), domain.ErrLifecycleUnavailable, clientport.ErrNotHandedOut)
}

// A consumer that never confirms its promotion leaves it outside the queue, so
// every preparation belongs to the conversation that was queued for it, whether
// that was before or after the unconfirmed promotion.
func TestReadIntentUnconfirmedPromotionNeverTakesAnotherPreparation(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx := context.Background()
	h := admit(t, s, "1")
	earlier, err := createOn(s, ctx, input("2"))
	if err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
	if err != nil || j.count() != writes {
		t.Fatal("stage wrote", err)
	}
	later, err := createOn(s, ctx, input("3"))
	if err != nil {
		t.Fatal(err)
	}
	for n, own := range []*liveConversation{earlier, later} {
		named, err := s.PrepareNext(ctx, 100)
		if err != nil || *named != own.handle.fixed || int(queueView(t, s, own).Binding.Reservation.Ordinal) != n+1 {
			t.Fatal("preparation taken by another turn", n, named, err)
		}
	}
	if _, err := prepareOn(s, ctx, 100); !errors.Is(err, domain.ErrTurnNotFound) {
		t.Fatal("an unconfirmed turn was reserved", err)
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil || view.Phase != turn.Admitted || view.Reserved || view.HasResult {
		t.Fatal(view, err)
	}
	if err := staged.Send(ctx, 100); !errors.Is(err, domain.ErrTurnTransition) || len(b.sent) != 0 || len(b.prepares) != 2 {
		t.Fatal("staged turn sent", err, b.sent)
	}
}
