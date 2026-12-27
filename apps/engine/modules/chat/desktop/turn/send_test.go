package turn

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func soon() string { return envelope.Decimal(uint64(time.Now().Add(10 * time.Second).UnixMilli())) }

// stepDeadline is what the sender of queued turns gives one of its steps.
func stepDeadline() uint64 { return uint64(time.Now().Add(10 * time.Second).UnixMilli()) }

// wired is one prepared, tool-disabled turn driven through the adapter.
func wired(t *testing.T) (*chatFixture, wire.ChatHandle) {
	t.Helper()
	f := newChatFixture(t)
	h, err := f.ingress.create(context.Background(), "wired", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	if handle, full, err := f.ingress.Next(context.Background(), stepDeadline()); err != nil || full || handle != h.HandleId {
		t.Fatal("prepared another handle", handle, full, err)
	}
	return f, *h
}

func send(t *testing.T, f *chatFixture, h wire.ChatHandle) {
	t.Helper()
	if err := f.ingress.Send(context.Background(), h.HandleId, stepDeadline()); err != nil {
		t.Fatal(err)
	}
}

func decoded[T any](t *testing.T, out *envelope.Outcome, err error) T {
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
	send(t, f, h)
	step(t, f, "observe", "observe", h)
	if f.physical.sends != 1 || f.physical.observes != 1 {
		t.Fatal(f.physical.sends, f.physical.observes)
	}
}

// A deadline the browser exchange cannot honor is refused before the handle or
// the facade is asked for anything.
func TestObserveRefusesAnUnusableDeadline(t *testing.T) {
	f, h := wired(t)
	writes, prepares := len(f.journal.entries), f.physical.prepares
	late := envelope.Decimal(uint64(time.Now().Add(time.Hour).UnixMilli()))
	for _, deadline := range []string{"1", late} {
		out, err := chatStartWireCall(t, f.ingress, "chat.conversation.observe", "unusable", wire.ChatAction{HandleId: h.HandleId, DeadlineMillis: deadline})
		if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal(deadline, out, err)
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

// A busy observation took nothing and its event is served again, so the caller
// is answered like one that found no news and asks again. A refusal would end
// its response.
func TestObserveDuringAnotherWriteAnswersNothingNew(t *testing.T) {
	f, h := wired(t)
	send(t, f, h)
	owned, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	asked := false
	f.journal.after = func(string) {
		if !asked {
			asked = true
			step(t, f, "observe", "busy", h)
		}
	}
	// Another task's admission, outside the ingress that serves the observation.
	other := owned.Binding
	other.TaskID, other.TurnID, other.OperationID = "other-task", "other-turn", "other"
	input := chatInput(false)
	if _, err := f.ingress.facade.Create(context.Background(), conversation.Input{Binding: other, Required: conversation.RequiredControls{Model: true, Effort: true, Mode: true}, Selection: Selection(input.Selection), Resolution: Resolution(input.Resolution), Prompt: input.Prompt}); err != nil {
		t.Fatal(err)
	}
	if !asked || f.physical.observes != 0 {
		t.Fatal("a busy observation reached the browser", asked, f.physical.observes)
	}
	step(t, f, "observe", "observe", h)
	if f.physical.observes != 1 {
		t.Fatal("the next observation did not read", f.physical.observes)
	}
}

// The sender of queued turns takes its two steps by the turn's own name.
func TestTheSendersStepsNameTheTurn(t *testing.T) {
	ctx := context.Background()
	deadline := uint64(time.Now().Add(10 * time.Second).UnixMilli())
	f := newChatFixture(t)
	h, err := f.ingress.create(ctx, "sender", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	if handle, full, err := f.ingress.Next(ctx, deadline); err != nil || full || handle != h.HandleId {
		t.Fatal(handle, full, err)
	}
	if err := f.ingress.Send(ctx, "absent", deadline); err != errHandleRefused {
		t.Fatal(err)
	}
	if err := f.ingress.Send(ctx, h.HandleId, deadline); err != nil || f.physical.sends != 1 {
		t.Fatal(err, f.physical.sends)
	}
	// Nothing is queued any more, which is no full house.
	if handle, full, err := f.ingress.Next(ctx, deadline); err == nil || full || handle != "" {
		t.Fatal(handle, full, err)
	}
}

func TestAnUnsentStepNamesItsTurnAndIsNotUnknown(t *testing.T) {
	f := newChatFixture(t)
	h, err := f.ingress.create(context.Background(), "unsent", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	f.physical.unsent = true
	if handle, full, err := f.ingress.Next(context.Background(), stepDeadline()); handle != h.HandleId || full || err != client.ErrNotHandedOut {
		t.Fatal(handle, full, err)
	}
	f, sent := wired(t)
	f.physical.unsent = true
	if err := f.ingress.Send(context.Background(), sent.HandleId, stepDeadline()); err != client.ErrNotHandedOut || f.physical.sends != 0 {
		t.Fatal(err)
	}
	f, read := wired(t)
	send(t, f, read)
	f.physical.unsent = true
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.observe", "unsent", wire.ChatAction{HandleId: read.HandleId, DeadlineMillis: soon()})
	// The answer goes on: the caller asks again and the turn is as it was.
	decoded[wire.Empty](t, out, err)
	if f.physical.observes != 0 {
		t.Fatal(f.physical.observes)
	}
	f.physical.unsent = false
	step(t, f, "observe", "after", read)
}
