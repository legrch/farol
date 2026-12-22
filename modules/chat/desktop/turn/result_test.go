package turn

import (
	"context"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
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

// Another turn's write holds Chat across a whole polling cycle. The events of
// this turn answer "nothing new" at the same cursor, the reads that have no such
// answer are refused busy rather than left unknown, and the waiting frames are
// then served once.
func TestPollingDuringAHeldWriteTakesNothingAndDeliversOnce(t *testing.T) {
	f, h := wired(t)
	step(t, f, "send", "send", h)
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
	input := chatInput(false)
	go func() {
		_, err := f.ingress.facade.Create(context.Background(), conversation.Input{Binding: other, Required: conversation.RequiredControls{Model: true, Effort: true, Mode: true}, Selection: Selection(input.Selection), Resolution: Resolution(input.Resolution), Prompt: input.Prompt})
		written <- err
	}()
	<-held
	read := wire.ChatHandleRequest{HandleId: h.HandleId}
	for _, cycle := range []string{"held-1", "held-2"} {
		step(t, f, "observe", cycle, h)
		if frames := events("0"); len(frames) != 0 {
			t.Fatal("a busy read served frames", frames)
		}
		for _, method := range []string{"state", "result"} {
			out, err := chatStartWireCall(t, f.ingress, "chat.conversation."+method, "", read)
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
