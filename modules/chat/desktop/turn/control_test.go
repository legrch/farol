package turn

import (
	"context"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
)

// Cancel and resume answer the contract's own result; its failure is returned
// unclassified, so the desktop reports it unknown.
func TestCancelAndResumeReachTheExactHandle(t *testing.T) {
	f, h := wired(t)
	step(t, f, "send", "send", h)
	writes := len(f.journal.entries)
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.cancel", "cancel", wire.ChatHandleRequest{HandleId: h.HandleId})
	decoded[wire.Empty](t, out, err)
	if len(f.journal.entries) == writes {
		t.Fatal("cancel never reached the conversation")
	}
	owned, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	want := owned.Conversation.Resume(context.Background())
	out, err = chatStartWireCall(t, f.ingress, "chat.conversation.resume", "resume", wire.ChatHandleRequest{HandleId: h.HandleId})
	var failure *conversation.Failure
	if want == nil {
		decoded[wire.Empty](t, out, err)
	} else if out != nil || !errors.As(err, &failure) || err.Error() != want.Error() {
		t.Fatal("resume failure was reshaped", out, err, want)
	}
}

// An unknown result ID is the contract's failure, returned unclassified; an
// unknown frame sequence is a status the contract answers itself.
func TestAcknowledgementsAnswerWhatTheContractSays(t *testing.T) {
	f, h := wired(t)
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.result.ack", "result-ack", wire.ChatResultAck{HandleId: h.HandleId, ResultId: "not-a-result"})
	var failure *conversation.Failure
	if out != nil || !errors.As(err, &failure) {
		t.Fatal(out, err)
	}
	out, err = chatStartWireCall(t, f.ingress, "chat.conversation.frame.ack", "frame-ack", wire.ChatFrameAck{HandleId: h.HandleId, Sequence: "99"})
	if ack := decoded[wire.ChatFrameAckResult](t, out, err); ack.Status != "missing" {
		t.Fatal(ack)
	}
}
