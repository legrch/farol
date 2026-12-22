package turn

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// One turn read and acknowledged entirely through the wire methods.
func TestSubmissionEventsResultAndAcknowledgementsOfOneTurn(t *testing.T) {
	f, h := wired(t)
	read := wire.ChatHandleRequest{HandleId: h.HandleId}
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.submission", "", read)
	if before := decoded[wire.ChatSubmissionState](t, out, err); before.Handle != h || before.State == "" {
		t.Fatal(before)
	}
	// Without a completed result the read fails and stays unknown.
	if out, err := chatStartWireCall(t, f.ingress, "chat.conversation.result", "", read); err == nil || out != nil {
		t.Fatal("unfinished result was shaped", out, err)
	}
	step(t, f, "send", "send", h)
	for _, operation := range []string{"observe-1", "observe-2", "observe-3", "observe-4"} {
		step(t, f, "observe", operation, h)
	}
	out, err = chatStartWireCall(t, f.ingress, "chat.conversation.events", "", wire.ChatEventsRequest{HandleId: h.HandleId, AfterSequence: "0"})
	frames := decoded[wire.ChatFrames](t, out, err).Frames
	if len(frames) == 0 || frames[0].Kind == "" || len(frames[0].Data) == 0 {
		t.Fatal(frames)
	}
	out, err = chatStartWireCall(t, f.ingress, "chat.conversation.frame.ack", "frame-ack", wire.ChatFrameAck{HandleId: h.HandleId, Sequence: frames[len(frames)-1].Sequence})
	if ack := decoded[wire.ChatFrameAckResult](t, out, err); ack.Status == "" {
		t.Fatal(ack)
	}
	out, err = chatStartWireCall(t, f.ingress, "chat.conversation.result", "", read)
	result := decoded[wire.ChatResult](t, out, err)
	if result.Handle != h || !result.Complete || result.Acknowledged || result.Text != "Useful before tool. Continued after read." || result.ConversationId == "" || result.ResultId == "" {
		t.Fatal(result)
	}
	out, err = chatStartWireCall(t, f.ingress, "chat.conversation.result.ack", "result-ack", wire.ChatResultAck{HandleId: h.HandleId, ResultId: result.ResultId})
	decoded[wire.Empty](t, out, err)
	out, err = chatStartWireCall(t, f.ingress, "chat.conversation.result", "", read)
	if acked := decoded[wire.ChatResult](t, out, err); !acked.Acknowledged {
		t.Fatal(acked)
	}
}
