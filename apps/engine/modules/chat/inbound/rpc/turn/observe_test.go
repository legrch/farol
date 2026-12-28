package turn

import (
	"context"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func TestSendAndObserveStepTheExactHandle(t *testing.T) {
	f, h := wired(t)
	send(t, f, h)
	step(t, f, "observe", h)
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
		// Also for a handle that names no turn: the service is not asked.
		for _, handle := range []string{h.HandleId, "unowned"} {
			out, err := f.call(t, "chat.conversation.observe", "unusable", wire.ChatAction{HandleId: handle, DeadlineMillis: deadline})
			if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(deadline, out, err)
			}
		}
		if _, err := f.asked(context.Background(), "chat.conversation.observe", "unusable", wire.ChatAction{HandleId: "unowned", DeadlineMillis: deadline}); err != errRequest {
			t.Fatal("the service was asked", err)
		}
	}
	if len(f.journal.entries) != writes || f.physical.prepares != prepares || f.physical.sends != 0 || f.physical.observes != 0 {
		t.Fatal("an unusable deadline had effects")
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
	f.journal.after = func(string) {
		if !asked {
			asked = true
			step(t, f, "busy", h)
		}
	}
	// Another task's admission, outside the calls that serve the observation.
	other := owned.Binding
	other.TaskID, other.TurnID, other.OperationID = "other-task", "other-turn", "other"
	if _, err := f.facade.Create(context.Background(), published(t, other)); err != nil {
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
	out, err := f.call(t, "chat.conversation.observe", "unsent", wire.ChatAction{HandleId: read.HandleId, DeadlineMillis: soon()})
	// The answer goes on: the caller asks again and the turn is as it was.
	decoded[wire.Empty](t, out, err)
	if string(out.Data) != `{}` || f.physical.observes != 0 {
		t.Fatal(f.physical.observes, string(out.Data))
	}
	f.physical.unsent = false
	step(t, f, "after", read)
}
