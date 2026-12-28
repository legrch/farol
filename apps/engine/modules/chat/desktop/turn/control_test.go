package turn

import (
	"errors"
	"testing"

	domainturn "github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An unknown result ID is the owner's failure, returned unclassified; an
// unknown frame sequence is a status the owner answers itself.
func TestAcknowledgementsAnswerWhatTheOwnerSays(t *testing.T) {
	f, h := wired(t)
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.result.ack", "result-ack", wire.ChatResultAck{HandleId: h.HandleId, ResultId: "not-a-result"})
	var code domainturn.Code
	if out != nil || !errors.As(err, &code) {
		t.Fatal(out, err)
	}
	out, err = chatStartWireCall(t, f.ingress, "chat.conversation.frame.ack", "frame-ack", wire.ChatFrameAck{HandleId: h.HandleId, Sequence: "99"})
	if ack := decoded[wire.ChatFrameAckResult](t, out, err); ack.Status != "missing" {
		t.Fatal(ack)
	}
}
