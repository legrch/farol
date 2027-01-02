package turn

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Another turn's write holds Chat across a whole polling cycle. The reads of
// this turn are refused busy rather than left unknown, the observation answers
// "nothing new", and the waiting frames are then served once at the same
// cursor.
func TestPollingDuringAHeldWriteTakesNothingAndDeliversOnce(t *testing.T) {
	f, h := wired(t)
	send(t, f, h)
	step(t, f, "accepted", h)
	owned, err := f.get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	events := func(after string) []wire.ChatFrame {
		out, err := f.call(t, "chat.conversation.events", "", wire.ChatEventsRequest{
			HandleId:      h.HandleId,
			AfterSequence: after,
		})
		return decoded[wire.ChatFrames](t, out, err).Frames
	}
	held, release, written := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	blocked := false
	f.records.after = func(string) {
		if !blocked {
			blocked = true
			close(held)
			<-release
		}
	}
	// Another task's admission, outside the calls that serve the reads.
	other := contracted(owned.Binding)
	other.TaskID, other.TurnID, other.OperationID = "other-task", "other-turn", "other"
	go func() {
		_, err := f.facade.AdmitReadIntent(context.Background(), other, strings.Repeat("a", 64))
		written <- err
	}()
	<-held
	read := wire.ChatHandleRequest{HandleId: h.HandleId}
	for _, cycle := range []string{"held-1", "held-2"} {
		step(t, f, cycle, h)
		for method, body := range map[string]any{
			"events": wire.ChatEventsRequest{
				HandleId:      h.HandleId,
				AfterSequence: "0",
			},
			"state":  read,
			"result": read,
		} {
			out, err := f.call(t, "chat.conversation."+method, "", body)
			if err != nil || out == nil || out.Status != "refused" || out.Code != string(conversationpeer.Busy) {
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
	step(t, f, "delta", h)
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
	if out, err := f.call(t, "chat.conversation.events", "", wire.ChatEventsRequest{
		HandleId:      h.HandleId,
		AfterSequence: "999",
	}); err == nil || out != nil {
		t.Fatal("a crossed cursor was answered", out, err)
	}
}

func TestAFrameIsNamedByTheTypeInItsBytes(t *testing.T) {
	frame, err := named(stream.Frame{
		Sequence: 9007199254740993,
		Kind:     "delta",
		Data:     []byte(`{"type":"response.created"}`),
	})
	if err != nil || frame.Sequence != 9007199254740993 || frame.Kind != "response.created" || string(frame.Data) != `{"type":"response.created"}` {
		t.Fatal(frame, err)
	}
	for _, data := range []string{"", "{", `{"type":1}`, `{"type":"a","type":"b"}`} {
		if frame, err := named(stream.Frame{
			Sequence: 1,
			Data:     []byte(data),
		}); frame != nil || err != errFrameInvalid {
			t.Fatal(data, frame, err)
		}
	}
}

// framed is an owner that answers its frames.
type framed struct {
	chatv1connect.TurnServiceHandler
	frames []*chatv1.TurnFrame
}

func (f framed) Events(context.Context, *chatv1.TurnEventsRequest) (*chatv1.TurnFrames, error) {
	return &chatv1.TurnFrames{Frames: f.frames}, nil
}

// The data of a frame leave as the bytes they are, whatever their order of keys,
// and a number that the desktop cannot hold is no answer.
func TestFramesAnswerTheExactJSON(t *testing.T) {
	for name, c := range map[string]struct {
		frames []*chatv1.TurnFrame
		want   string
		lost   bool
	}{
		"none": {nil, `{"frames":[]}`, false},
		"one": {[]*chatv1.TurnFrame{{
			Sequence: 18446744073709551615,
			Kind:     "k",
			Data:     []byte(`{"z":1.50,"type":"k","a":9007199254740991}`),
		}}, `{"frames":[{"sequence":"18446744073709551615","kind":"k","data":{"z":1.50,"type":"k","a":9007199254740991}}]}`, false},
		"wide": {[]*chatv1.TurnFrame{{
			Sequence: 1,
			Kind:     "k",
			Data:     []byte(`{"a":9007199254740993}`),
		}}, `{"frames":[{"sequence":"1","kind":"k","data":{"a":9007199254740993}}]}`, true},
	} {
		server := connect.NewServer()
		chatv1connect.RegisterTurnServiceHandler(server, framed{frames: c.frames})
		opened, err := rpc.Bind(server, invocation.Name, chatv1connect.TurnServiceEventsProcedure)
		if err != nil {
			t.Fatal(name, err)
		}
		out, err := listing.Read(unread)(opened["chat.conversation.events"]).Handle(context.Background(), envelope.Request{Body: json.RawMessage(`{"handleId":"h","afterSequence":"0"}`)})
		if c.lost != (err != nil) || !c.lost && string(out.Data) != c.want {
			t.Fatal(name, out, err)
		}
	}
}
