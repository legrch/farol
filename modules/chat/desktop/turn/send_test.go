package turn

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func soon() string { return desktop.Decimal(uint64(time.Now().Add(10 * time.Second).UnixMilli())) }

// wired is one prepared, tool-disabled turn driven through the wire methods.
func wired(t *testing.T) (*chatFixture, wire.ChatHandle) {
	t.Helper()
	f := newChatFixture(t)
	h, err := f.ingress.create(context.Background(), "wired", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.prepare", "prepare", wire.ChatDeadline{DeadlineMillis: soon()})
	if p := decoded[wire.ChatPrepared](t, out, err); p.Handle != *h {
		t.Fatal("prepared another handle", p)
	}
	return f, *h
}

func decoded[T any](t *testing.T, out *desktop.Outcome, err error) T {
	t.Helper()
	var v T
	if err != nil || out == nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	if err := json.Unmarshal(out.Data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func step(t *testing.T, f *chatFixture, method, operation string, h wire.ChatHandle) {
	t.Helper()
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation."+method, operation, wire.ChatAction{HandleId: h.HandleId, DeadlineMillis: soon()})
	decoded[wire.Empty](t, out, err)
}

func TestSendAndObserveStepTheExactHandle(t *testing.T) {
	f, h := wired(t)
	step(t, f, "send", "send", h)
	step(t, f, "observe", "observe", h)
	if f.physical.sends != 1 || f.physical.observes != 1 {
		t.Fatal(f.physical.sends, f.physical.observes)
	}
}

// A deadline the browser exchange cannot honor is refused before the handle or
// the facade is asked for anything.
func TestSendObserveAndPrepareRefuseAnUnusableDeadline(t *testing.T) {
	f, h := wired(t)
	writes, prepares := len(f.journal.entries), f.physical.prepares
	late := desktop.Decimal(uint64(time.Now().Add(time.Hour).UnixMilli()))
	for _, deadline := range []string{"1", late} {
		for method, body := range map[string]any{
			"send":    wire.ChatAction{HandleId: h.HandleId, DeadlineMillis: deadline},
			"observe": wire.ChatAction{HandleId: h.HandleId, DeadlineMillis: deadline},
			"prepare": wire.ChatDeadline{DeadlineMillis: deadline},
		} {
			out, err := chatStartWireCall(t, f.ingress, "chat.conversation."+method, "unusable", body)
			if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(method, deadline, out, err)
			}
		}
	}
	if len(f.journal.entries) != writes || f.physical.prepares != prepares || f.physical.sends != 0 || f.physical.observes != 0 {
		t.Fatal("an unusable deadline had effects")
	}
}

func TestSendRunsTheRetainedCheckBeforeDisclosure(t *testing.T) {
	f, h := wired(t)
	owned, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("disclosure withdrawn")
	retained := f.ingress.Retain("retained", owned.Binding, owned.Conversation, func(context.Context) error { return refused })
	if err := retained.Send(context.Background(), 10000); err != refused || f.physical.sends != 0 {
		t.Fatal("retained check did not guard Send", err, f.physical.sends)
	}
}
