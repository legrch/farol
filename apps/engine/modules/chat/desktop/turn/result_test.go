package turn

import (
	"context"
	"testing"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// One turn read and acknowledged entirely through the wire methods.
func TestEventsResultAndAcknowledgementsOfOneTurn(t *testing.T) {
	f, h := wired(t)
	read := wire.ChatHandleRequest{HandleId: h.HandleId}
	// Without a completed result the read fails and stays unknown.
	if out, err := chatStartWireCall(t, f.ingress, "chat.conversation.result", "", read); err == nil || out != nil {
		t.Fatal("unfinished result was shaped", out, err)
	}
	send(t, f, h)
	for _, operation := range []string{"observe-1", "observe-2", "observe-3", "observe-4"} {
		step(t, f, "observe", operation, h)
	}
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.events", "", wire.ChatEventsRequest{HandleId: h.HandleId, AfterSequence: "0"})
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

// Another turn's write holds Chat across a whole polling cycle. The reads of
// this turn are refused busy rather than left unknown, the observation answers
// "nothing new", and the waiting frames are then served once at the same
// cursor.
func TestPollingDuringAHeldWriteTakesNothingAndDeliversOnce(t *testing.T) {
	f, h := wired(t)
	send(t, f, h)
	step(t, f, "observe", "accepted", h)
	owned, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	events := func(after string) []wire.ChatFrame {
		out, err := chatStartWireCall(t, f.ingress, "chat.conversation.events", "", wire.ChatEventsRequest{HandleId: h.HandleId, AfterSequence: after})
		return decoded[wire.ChatFrames](t, out, err).Frames
	}
	held, release, written := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	blocked := false
	f.journal.after = func(string) {
		if !blocked {
			blocked = true
			close(held)
			<-release
		}
	}
	// Another task's admission, outside the ingress that serves the reads.
	other := owned.Binding
	other.TaskID, other.TurnID, other.OperationID = "other-task", "other-turn", "other"
	go func() {
		_, err := f.ingress.facade.Create(context.Background(), published(other))
		written <- err
	}()
	<-held
	read := wire.ChatHandleRequest{HandleId: h.HandleId}
	for _, cycle := range []string{"held-1", "held-2"} {
		step(t, f, "observe", cycle, h)
		for method, body := range map[string]any{"events": wire.ChatEventsRequest{HandleId: h.HandleId, AfterSequence: "0"}, "state": read, "result": read} {
			out, err := chatStartWireCall(t, f.ingress, "chat.conversation."+method, "", body)
			if err != nil || out == nil || out.Status != "refused" || out.Code != conversation.BusyCode {
				t.Fatal(method, out, err)
			}
		}
	}
	close(release)
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	first := events("0")
	if len(first) == 0 || first[0].Kind != "response.created" {
		t.Fatal(first)
	}
	cursor := first[len(first)-1].Sequence
	step(t, f, "observe", "delta", h)
	next := events(cursor)
	if len(next) == 0 {
		t.Fatal("the next event did not arrive")
	}
	for _, frame := range next {
		if frame.Kind == "response.created" {
			t.Fatal("the first event was delivered twice", next)
		}
	}
	if f.physical.sends != 1 || f.physical.observes != 2 || f.count("cancel") != 0 {
		t.Fatal(f.physical.sends, f.physical.observes, f.count("cancel"))
	}
	// Any other failure of the read stays a failure.
	if out, err := chatStartWireCall(t, f.ingress, "chat.conversation.events", "", wire.ChatEventsRequest{HandleId: h.HandleId, AfterSequence: "999"}); err == nil || out != nil {
		t.Fatal("a crossed cursor was answered", out, err)
	}
}

func TestAFrameIsNamedByTheTypeInItsBytes(t *testing.T) {
	frame, err := wireFrame(stream.Frame{Sequence: 9007199254740993, Kind: "delta", Data: []byte(`{"type":"response.created"}`)})
	if err != nil || frame.Sequence != "9007199254740993" || frame.Kind != "response.created" || string(frame.Data) != `{"type":"response.created"}` {
		t.Fatal(frame, err)
	}
	for _, data := range []string{"", "{", `{"type":1}`, `{"type":"a","type":"b"}`} {
		if frame, err := wireFrame(stream.Frame{Sequence: 1, Data: []byte(data)}); frame != nil || err != errFrameInvalid {
			t.Fatal(data, frame, err)
		}
	}
}
