package turn

import (
	"errors"
	"testing"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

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
