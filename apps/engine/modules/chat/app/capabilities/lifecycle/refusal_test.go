package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
)

// Another turn's write holds the preparation and the Send off ahead of any write
// or page step of their own, so each goes on once it is over.
func TestAStepThatWorkInFlightHeldOffIsTakenLater(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	c, ctx := s, context.Background()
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

func TestAReadThatWorkInFlightHeldOffIsBusy(t *testing.T) {
	s, c, _, j := sentConversation(t)
	live, ctx := c, context.Background()
	w := newOtherWriter(t, s, j)
	w.start()
	_, result := live.Result(ctx)
	_, events := live.Events(ctx, 0)
	calls := map[string]error{
		"observe": live.Observe(ctx, 100), "result": result, "events": events,
		"state": live.WithConversation(ctx, func(domainconversation.State) error { return nil }),
	}
	_, frame := live.AcknowledgeFrame(ctx, 1)
	acks := []error{live.acknowledge(ctx, "result"), frame}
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
	live, ctx := (*liveConversation)(nil), context.Background()
	_, result := live.Result(ctx)
	_, events := live.Events(ctx, 0)
	_, frame := live.AcknowledgeFrame(ctx, 1)
	for _, err := range []error{live.Send(ctx, 100), live.Observe(ctx, 100), result, events, frame, live.acknowledge(ctx, "result"), live.WithConversation(ctx, func(domainconversation.State) error { return nil })} {
		classedAs(t, err, domainlifecycle.Invalid, nil)
	}
}
