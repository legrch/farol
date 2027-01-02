package turn

import (
	"context"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The first progress of a queued turn is its whole Send, and another one that comes
// during it asks the page nothing. Only the next looks at the page.
func TestAQueuedTurnIsSentByItsFirstProgress(t *testing.T) {
	f := newChatFixture(t)
	h, err := f.create(context.Background(), "queued", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	during := 0
	f.physical.verifyHook = func() {
		during++
		step(t, f, "during", *h)
	}
	step(t, f, "first", *h)
	if during != 1 || f.physical.prepares != 1 || f.physical.sends != 1 || f.physical.observes != 0 {
		t.Fatal(during, f.physical.prepares, f.physical.sends, f.physical.observes)
	}
	step(t, f, "second", *h)
	if f.physical.prepares != 1 || f.physical.sends != 1 || f.physical.observes != 1 {
		t.Fatal(f.physical.prepares, f.physical.sends, f.physical.observes)
	}
}

// A Send whose record was lost may have gone out: every later progress says so too.
func TestAnUnknownSendIsUnknownToEveryProgress(t *testing.T) {
	f, h := wired(t)
	f.records.fail = "send-settled"
	for _, operation := range []string{"first", "again"} {
		out, err := f.call(t, "chat.conversation.observe", operation, wire.ChatAction{
			HandleId:       h.HandleId,
			DeadlineMillis: soon(),
		})
		if out != nil || err == nil {
			t.Fatal(out, err)
		}
	}
	if f.physical.prepares != 1 || f.physical.sends != 1 || f.physical.observes != 0 {
		t.Fatal(f.physical.prepares, f.physical.sends, f.physical.observes)
	}
}

func TestSendAndObserveStepTheExactHandle(t *testing.T) {
	f, h := wired(t)
	send(t, f, h)
	step(t, f, "observe", h)
	if f.physical.sends != 1 || f.physical.observes != 1 {
		t.Fatal(f.physical.sends, f.physical.observes)
	}
}

// A deadline that the browser exchange cannot honor leaves no time for a look, and
// says nothing of a Send, which has its own.
func TestAnUnusableDeadlineRefusesOnlyTheLook(t *testing.T) {
	far := envelope.Decimal(uint64(time.Now().Add(time.Hour).UnixMilli()))
	for _, deadline := range []string{"1", far} {
		f, h := wired(t)
		ask := func(handle string) *envelope.Outcome {
			out, err := f.call(t, "chat.conversation.observe", "late", wire.ChatAction{
				HandleId:       handle,
				DeadlineMillis: deadline,
			})
			if err != nil || out == nil {
				t.Fatal(deadline, out, err)
			}
			return out
		}
		if out := ask(h.HandleId); out.Status != "ok" || f.physical.sends != 1 {
			t.Fatal(deadline, out, f.physical.sends)
		}
		for _, handle := range []string{h.HandleId, "unowned"} {
			if out := ask(handle); out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(deadline, handle, out)
			}
		}
		if f.physical.sends != 1 || f.physical.observes != 0 {
			t.Fatal("an unusable deadline asked the page", f.physical.sends, f.physical.observes)
		}
		// The turn goes on.
		step(t, f, "in-time", h)
		if f.physical.observes != 1 {
			t.Fatal(f.physical.observes)
		}
	}
}

// A busy observation took nothing and its event is served again, so the caller
// is answered like one that found no news and asks again. A refusal would end
// its response.
func TestObserveDuringAnotherWriteAnswersNothingNew(t *testing.T) {
	f, h := wired(t)
	send(t, f, h)
	owned, err := f.get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	asked := false
	f.records.after = func(string) {
		if !asked {
			asked = true
			step(t, f, "busy", h)
		}
	}
	// Another task's admission, outside the calls that serve the observation.
	other := contracted(owned.Binding)
	other.TaskID, other.TurnID, other.OperationID = "other-task", "other-turn", "other"
	if _, err := f.facade.AdmitReadIntent(context.Background(), other, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if !asked || f.physical.observes != 0 {
		t.Fatal("a busy observation reached the browser", asked, f.physical.observes)
	}
	step(t, f, "observe", h)
	if f.physical.observes != 1 {
		t.Fatal("the next observation did not read", f.physical.observes)
	}
}

func TestAnUnsentObservationAnswersNothingNew(t *testing.T) {
	f, read := wired(t)
	send(t, f, read)
	f.physical.unsent = true
	out, err := f.call(t, "chat.conversation.observe", "unsent", wire.ChatAction{
		HandleId:       read.HandleId,
		DeadlineMillis: soon(),
	})
	// The answer goes on: the caller asks again and the turn is as it was.
	decoded[wire.Empty](t, out, err)
	if string(out.Data) != `{}` || f.physical.observes != 0 {
		t.Fatal(f.physical.observes, string(out.Data))
	}
	f.physical.unsent = false
	step(t, f, "after", read)
}
