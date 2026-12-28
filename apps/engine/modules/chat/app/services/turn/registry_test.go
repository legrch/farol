package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestARetainedTurnIsReachedLikeAnAdmittedOne(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	outside := &scriptedLive{name: "outside"}
	view := new(int)
	binding := turn.TurnBinding{TurnID: "outside"}
	if _, err := r.Retain(ctx, RetainCommand{Handle: "outside", Binding: binding, Live: outside, View: view}); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(ctx, GetQuery{Handle: "outside", View: func(capability.LiveConversation) any { t.Error("another view"); return nil }})
	if err != nil || got.Binding != binding || got.View != any(view) {
		t.Fatal(got, err)
	}
	if _, err := r.Send(ctx, SendCommand{Handle: "outside"}); err != nil || outside.sent != 1 {
		t.Fatal(err, outside.sent)
	}
	r.chats.prepared = &binding
	if next, err := r.Next(ctx, NextCommand{}); err != nil || next.Handle != "outside" {
		t.Fatal(next, err)
	}
	r.create(t, "operation")
	if r.counts(t) != (CountResult{Retained: 2, Claimed: 1}) {
		t.Fatal(r.counts(t))
	}
}

// A consumer compares the view to tell a turn that was replaced.
func TestTheViewOfATurnIsMadeOnce(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	admitted := r.create(t, "operation")
	made := 0
	view := func(live capability.LiveConversation) any {
		made++
		if live != r.chats.live {
			t.Error("the view of another conversation")
		}
		return new(int)
	}
	first, err := r.Get(ctx, GetQuery{Handle: admitted.Handle, View: view})
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.Get(ctx, GetQuery{Handle: admitted.Handle, View: view})
	if err != nil || made != 1 || first.View != second.View || first.Binding != admitted.Binding {
		t.Fatal(first, second, made, err)
	}
}

func TestAnUnknownHandleReachesNothing(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	for name, call := range map[string]func() error{
		"get":     func() error { _, err := r.Get(ctx, GetQuery{Handle: "none"}); return err },
		"send":    func() error { _, err := r.Send(ctx, SendCommand{Handle: "none"}); return err },
		"observe": func() error { _, err := r.Observe(ctx, ObserveCommand{Handle: "none"}); return err },
		"result":  func() error { _, err := r.Read(ctx, ReadQuery{Handle: "none"}); return err },
		"events":  func() error { _, err := r.Events(ctx, EventsQuery{Handle: "none"}); return err },
		"state":   func() error { _, err := r.State(ctx, StateQuery{Handle: "none"}); return err },
		"ack":     func() error { _, err := r.Acknowledge(ctx, AcknowledgeCommand{Handle: "none"}); return err },
		"frame":   func() error { _, err := r.AcknowledgeFrame(ctx, AcknowledgeFrameCommand{Handle: "none"}); return err },
		"retain":  func() error { _, err := r.Retain(ctx, RetainCommand{Handle: "none"}); return err },
	} {
		if err := call(); err != ErrHandleRefused {
			t.Fatal(name, err)
		}
	}
}

// Every use of a retained turn can take as long as its page does. None of them may
// hold off the admission or the read of another turn.
func TestNoUseOfARetainedTurnHoldsTheRegistry(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	var ran []string
	live := &scriptedLive{step: func(_ context.Context, call string) { ran = append(ran, call); r.free(t, call) }}
	before := func(context.Context) error { ran = append(ran, "check"); r.free(t, "check"); return nil }
	if _, err := r.Retain(ctx, RetainCommand{Handle: "live", Live: live, BeforeSend: before}); err != nil {
		t.Fatal(err)
	}
	r.chats.prepared = &turn.TurnBinding{}
	r.chats.preparing = func() { ran = append(ran, "prepare"); r.free(t, "prepare") }
	_, send := r.Send(ctx, SendCommand{Handle: "live"})
	_, observe := r.Observe(ctx, ObserveCommand{Handle: "live"})
	_, read := r.Read(ctx, ReadQuery{Handle: "live"})
	_, events := r.Events(ctx, EventsQuery{Handle: "live"})
	_, state := r.State(ctx, StateQuery{Handle: "live"})
	_, ack := r.Acknowledge(ctx, AcknowledgeCommand{Handle: "live"})
	_, frame := r.AcknowledgeFrame(ctx, AcknowledgeFrameCommand{Handle: "live"})
	_, next := r.Next(ctx, NextCommand{})
	if err := errors.Join(send, observe, read, events, state, ack, frame, next); err != nil || len(ran) != 9 {
		t.Fatal(err, ran)
	}
}
