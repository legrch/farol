package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

var portSentinels = []error{capability.ErrBusy, capability.ErrFull, client.ErrNotHandedOut}

// classedAs checks that err is original and, of the port's sentinels, only want.
func classedAs(t *testing.T, err, original, want error) {
	t.Helper()
	var code domainlifecycle.Code
	if !errors.Is(err, original) || err.Error() != original.Error() || errors.As(original, &code) && !errors.As(err, &code) {
		t.Fatal("the original error was lost", err, original)
	}
	for _, sentinel := range portSentinels {
		if errors.Is(err, sentinel) != (sentinel == want) {
			t.Fatal("classed as", sentinel, err)
		}
	}
}

func TestConversationsAdmitPrepareAndFollow(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, ctx := NewConversations(s), context.Background()
	in := input("1")
	first, err := c.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if binding, err := c.PrepareNext(ctx, 100); err != nil || *binding != in.Binding {
		t.Fatal(binding, err)
	}
	b.events = observations("user-1", "reply-1", "pear")
	if err := first.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if err := first.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	result, err := first.Result(ctx)
	if err != nil || result.Text != "pear" {
		t.Fatal(result, err)
	}
	if err := first.WithConversation(ctx, func(domainconversation.State) error { return errors.New("inspected") }); err == nil || err.Error() != "inspected" {
		t.Fatal(err)
	}
	if frames, err := first.Events(ctx, 0); err != nil || len(frames) == 0 {
		t.Fatal(frames, err)
	}
	other := in.Binding
	other.ParticipantID = "another"
	if err := first.AcknowledgeResult(ctx, other, result.ResultID); err != turn.Correlation {
		t.Fatal("wrong participant acknowledged the answer", err)
	}
	if held, err := first.Result(ctx); err != nil || held.Acknowledged || held.Text != result.Text {
		t.Fatal(held, err)
	}
	if err := first.AcknowledgeResult(ctx, in.Binding, result.ResultID); err != nil {
		t.Fatal(err)
	}
	second, err := c.Follow(ctx, first, followInput())
	if err != nil || second == nil {
		t.Fatal(second, err)
	}
	if binding, err := c.PrepareNext(ctx, 100); err != nil || *binding != followInput().Binding {
		t.Fatal(binding, err)
	}
}

func TestConversationsKeepTheGuardOfAnAuthorizedOne(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, ctx := NewConversations(s), context.Background()
	refused, asked := errors.New("not now"), 0
	live, err := c.CreateAuthorized(ctx, input("1"), func(context.Context, capability.SendCurrent) error { asked++; return refused })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	// The refusal ends the turn unsent, which is no failure of Send.
	if err := live.Send(ctx, 100); err != nil || asked != 1 || len(b.sent) != 0 {
		t.Fatal(err, asked, b.sent)
	}
}

// An absent conversation must read as absent: a typed nil would be retained.
func TestARefusedAdmissionReturnsNoConversation(t *testing.T) {
	s, _, _, _ := conversationOwner(t)
	c, ctx := NewConversations(s), context.Background()
	previous, err := c.Create(ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	var none domainconversation.Input
	if live, err := c.Create(ctx, none); live != nil || err == nil {
		t.Fatal(live, err)
	}
	if live, err := c.CreateAuthorized(ctx, input("2"), nil); live != nil || err == nil {
		t.Fatal(live, err)
	}
	if live, err := c.Follow(ctx, previous, none); live != nil || err == nil {
		t.Fatal(live, err)
	}
}

type foreignLive struct{ capability.LiveConversation }

func TestFollowRefusesAConversationOfAnotherOwner(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	other, _, _, _ := conversationOwner(t)
	ctx := context.Background()
	theirs, err := NewConversations(other).Create(ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	for name, previous := range map[string]capability.LiveConversation{"none": nil, "foreign": foreignLive{}, "absent": Live{}, "another owner's": theirs} {
		if live, err := NewConversations(s).Follow(ctx, previous, followInput()); live != nil || !errors.Is(err, domainlifecycle.Invalid) && !errors.Is(err, domainlifecycle.Mismatch) || len(j.writes) != 0 {
			t.Fatal(name, live, err)
		}
	}
}

func TestOnlyAPreparationReportsThatEveryPageIsInUse(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, ctx := NewConversations(s), context.Background()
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
	classedAs(t, err, turn.Capacity, capability.ErrFull)

	// The full queue of an admission is the same code and is not classified.
	s, _, _, _ = conversationOwner(t)
	c = NewConversations(s)
	for n := 1; err != nil && n <= 1000; n++ {
		if _, err = c.Create(ctx, input(fmt.Sprint(n))); err != nil {
			break
		}
		err = errors.New("not yet full")
	}
	classedAs(t, err, turn.Capacity, nil)
}

func TestWhatNoBrowserWasGivenIsNamed(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, ctx := NewConversations(s), context.Background()
	if _, err := c.Create(ctx, input("1")); err != nil {
		t.Fatal(err)
	}
	b.unsent = "prepare"
	binding, err := c.PrepareNext(ctx, 100)
	if binding == nil || *binding != route("1") {
		t.Fatal(binding)
	}
	classedAs(t, err, domainlifecycle.Unavailable, client.ErrNotHandedOut)
	b.unsent = ""
	live, err := c.Create(ctx, input("2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	b.unsent = "send"
	classedAs(t, live.Send(ctx, 100), domainlifecycle.Unavailable, client.ErrNotHandedOut)
}

// Another turn's write holds the preparation and the Send off ahead of any write
// or page step of their own, so each goes on once it is over.
func TestAStepThatWorkInFlightHeldOffIsTakenLater(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	c, ctx := NewConversations(s), context.Background()
	live, err := c.Create(ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	heldOff := func(step func() error) {
		t.Helper()
		before := j.count()
		w := newOtherWriter(t, s, j)
		w.start()
		classedAs(t, step(), domainlifecycle.Busy, capability.ErrBusy)
		w.finish()
		j.hook = nil
		if j.count() != before+1 {
			t.Fatal("the held step wrote", j.count()-before)
		}
	}
	heldOff(func() error {
		binding, err := c.PrepareNext(ctx, 100)
		if binding != nil || len(b.prepares) != 0 {
			t.Fatal(binding, len(b.prepares))
		}
		return err
	})
	if binding, err := c.PrepareNext(ctx, 100); err != nil || *binding != route("1") {
		t.Fatal(binding, err)
	}
	if _, err := cancelOn(s, ctx, s.handles[route("other").OperationID], "other-ended"); err != nil {
		t.Fatal(err)
	}
	// The fixture's other writer admits only once, so this write is a bare one.
	s.deps.Gate.Lock()
	s.pending = &mutation{}
	s.deps.Gate.Unlock()
	held := live.Send(ctx, 100)
	s.deps.Gate.Lock()
	s.pending = nil
	s.deps.Gate.Unlock()
	classedAs(t, held, domainlifecycle.Busy, capability.ErrBusy)
	if len(b.sent) != 0 {
		t.Fatal("the held Send reached the page")
	}
	if err := live.Send(ctx, 100); err != nil || len(b.sent) != 1 {
		t.Fatal(err, len(b.sent))
	}
}

// Of two observations that both saw an unreleased turn, the later one finds it
// over. That is no failure, and no page is asked.
func TestATurnThatIsOverHasNothingMoreToShow(t *testing.T) {
	s, c, b, _ := sentConversation(t)
	live, ctx := c.Live(), context.Background()
	for range 3 {
		observeOK(t, c)
	}
	result, err := live.Result(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	if c.handle.releasedRevision == 0 {
		t.Fatal("the turn was not released")
	}
	b.observeHook = func(browser.ObserveRequest) { t.Error("the page was asked") }
	if err := live.Observe(ctx, 100); err != nil || s.unknown {
		t.Fatal(err, s.unknown)
	}
}

func TestAReadThatWorkInFlightHeldOffIsBusy(t *testing.T) {
	s, c, _, j := sentConversation(t)
	live, ctx := c.Live(), context.Background()
	w := newOtherWriter(t, s, j)
	w.start()
	_, result := live.Result(ctx)
	_, events := live.Events(ctx, 0)
	calls := map[string]error{
		"observe": live.Observe(ctx, 100), "result": result, "events": events,
		"state": live.WithConversation(ctx, func(domainconversation.State) error { return nil }),
	}
	_, frame := live.AcknowledgeFrame(ctx, 1)
	acks := []error{live.Acknowledge(ctx, "result"), frame}
	w.finish()
	for name, err := range calls {
		if !errors.Is(err, domainlifecycle.Busy) {
			t.Fatal("not held off", name, err)
		}
		classedAs(t, err, domainlifecycle.Busy, capability.ErrBusy)
	}
	for _, err := range acks {
		if errors.Is(err, capability.ErrBusy) {
			t.Fatal("an acknowledgement was classified", err)
		}
	}
}

func TestAnAbsentConversationRefusesEveryCall(t *testing.T) {
	live, ctx := (*Conversation)(nil).Live(), context.Background()
	_, result := live.Result(ctx)
	_, events := live.Events(ctx, 0)
	_, frame := live.AcknowledgeFrame(ctx, 1)
	for _, err := range []error{live.Send(ctx, 100), live.Observe(ctx, 100), result, events, frame, live.Acknowledge(ctx, "result"), live.WithConversation(ctx, func(domainconversation.State) error { return nil })} {
		classedAs(t, err, domainlifecycle.Invalid, nil)
	}
}
