package turn

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An unknown frame sequence is a status the owner answers itself.
func TestAnUnknownSequenceIsAnswered(t *testing.T) {
	f, h := wired(t)
	out, err := f.call(t, "chat.conversation.frame.ack", "frame-ack", wire.ChatFrameAck{
		HandleId: h.HandleId,
		Sequence: "99",
	})
	if ack := decoded[wire.ChatFrameAckResult](t, out, err); ack.Status != "missing" || string(out.Data) != `{"status":"missing"}` {
		t.Fatal(ack, string(out.Data))
	}
}
