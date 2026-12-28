package turn

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// One turn read and acknowledged entirely through the wire methods.
func TestEventsResultAndAcknowledgementsOfOneTurn(t *testing.T) {
	f, h := wired(t)
	read := wire.ChatHandleRequest{HandleId: h.HandleId}
	// Without a completed result the read fails and stays unknown.
	if out, err := f.call(t, "chat.conversation.result", "", read); err == nil || out != nil {
		t.Fatal("unfinished result was shaped", out, err)
	}
	send(t, f, h)
	for _, operation := range []string{"observe-1", "observe-2", "observe-3", "observe-4"} {
		step(t, f, operation, h)
	}
	out, err := f.call(t, "chat.conversation.events", "", wire.ChatEventsRequest{HandleId: h.HandleId, AfterSequence: "0"})
	frames := decoded[wire.ChatFrames](t, out, err).Frames
	if len(frames) == 0 || frames[0].Kind == "" || len(frames[0].Data) == 0 {
		t.Fatal(frames)
	}
	out, err = f.call(t, "chat.conversation.frame.ack", "frame-ack", wire.ChatFrameAck{HandleId: h.HandleId, Sequence: frames[len(frames)-1].Sequence})
	if ack := decoded[wire.ChatFrameAckResult](t, out, err); ack.Status == "" {
		t.Fatal(ack)
	}
	out, err = f.call(t, "chat.conversation.result", "", read)
	result := decoded[wire.ChatResult](t, out, err)
	if result.Handle != h || !result.Complete || result.Acknowledged || result.Text != "Useful before tool. Continued after read." || result.ConversationId == "" || result.ResultId == "" {
		t.Fatal(result)
	}
	out, err = f.call(t, "chat.conversation.result.ack", "result-ack", wire.ChatResultAck{HandleId: h.HandleId, ResultId: result.ResultId})
	decoded[wire.Empty](t, out, err)
	if string(out.Data) != `{}` {
		t.Fatal(string(out.Data))
	}
	out, err = f.call(t, "chat.conversation.result", "", read)
	if acked := decoded[wire.ChatResult](t, out, err); !acked.Acknowledged {
		t.Fatal(acked)
	}
}

func TestResultAnswersTheExactJSON(t *testing.T) {
	f, h := wired(t)
	send(t, f, h)
	for _, operation := range []string{"observe-1", "observe-2", "observe-3", "observe-4"} {
		step(t, f, operation, h)
	}
	out, err := f.call(t, "chat.conversation.result", "", wire.ChatHandleRequest{HandleId: h.HandleId})
	decoded[wire.ChatResult](t, out, err)
	named, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	selection := `{"provider":"farol","alias":"chatgpt","accountId":"controlled-account","modelId":"controlled-model","effort":"low","mode":"standard","connectorId":"","connectorGrantId":"","toolsEnabled":false}`
	seen := func(value string) string {
		return `{"source":"public-control","value":"` + value + `","literal":"` + value + `"}`
	}
	want := `{"handle":` + string(named) + `,"conversationId":"conversation-` + h.Binding.TaskId + `","userTurnId":"user-` + h.Binding.TurnId + `","replyId":"reply-` + h.Binding.TurnId + `","resultId":"wired",` +
		`"evidence":{"requested":` + selection + `,"resolution":{"requestedAlias":"chatgpt","requestedExecutor":"browser","requestedEffort":"low","requestedMode":"standard","configSHA256":"` + strings.Repeat("a", 64) + `","translationId":"configured","resolved":` + selection + `},"resolutionSource":"configured",` +
		`"admitted":` + selection + `,"admissionSource":"chat-policy","observed":{"model":` + seen("controlled-model") + `,"effort":` + seen("low") + `,"mode":` + seen("standard") + `,"connector":{"source":"unknown","value":"","literal":""},"observedAtMillis":"1"},"observationSource":"field-facts","evidenceId":"proof-wired","pinnedSource":"configured-pinned-scope"},` +
		`"phase":"result-ready","outcome":"completed","code":"PROVIDER_COMPLETED","text":"Useful before tool. Continued after read.","complete":true,"acknowledged":false}`
	if string(out.Data) != want {
		t.Fatal(string(out.Data))
	}
}

// Nothing was verified for a turn that was never sent. The desktop still learns
// that it was not, and can take the result.
func TestAnUnsentTurnShowsItsResult(t *testing.T) {
	for name, c := range map[string]struct {
		code string
		turn func(*testing.T) (*chatFixture, wire.ChatHandle)
	}{
		"without a page": {"NOT_DISPATCHED", func(t *testing.T) (*chatFixture, wire.ChatHandle) {
			f := newChatFixture(t)
			h, err := f.create(context.Background(), "unsent", chatInput(false))
			if err != nil {
				t.Fatal(err)
			}
			f.physical.unsent = true
			if out, err := f.turns.Next(context.Background(), turnsvc.NextCommand{DeadlineMillis: stepDeadline()}); !errors.Is(err, client.ErrNotHandedOut) {
				t.Fatal(out, err)
			}
			return f, *h
		}},
		"before its check": {"SEND_NOT_SENT", func(t *testing.T) (*chatFixture, wire.ChatHandle) {
			f, h := wired(t)
			f.physical.unsent = true
			if _, err := f.turns.Send(context.Background(), turnsvc.SendCommand{Handle: h.HandleId, DeadlineMillis: stepDeadline()}); !errors.Is(err, client.ErrNotHandedOut) {
				t.Fatal(err)
			}
			return f, h
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f, h := c.turn(t)
			read := wire.ChatHandleRequest{HandleId: h.HandleId}
			out, err := f.call(t, "chat.conversation.result", "", read)
			got := decoded[wire.ChatResult](t, out, err)
			if got.Code != c.code || got.Evidence.EvidenceId != "" || f.physical.sends != 0 {
				t.Fatal(got)
			}
			out, err = f.call(t, "chat.conversation.result.ack", "ack", wire.ChatResultAck{HandleId: h.HandleId, ResultId: got.ResultId})
			decoded[wire.Empty](t, out, err)
			out, err = f.call(t, "chat.conversation.result", "", read)
			if !decoded[wire.ChatResult](t, out, err).Acknowledged {
				t.Fatal("the result of an unsent turn was not taken")
			}
		})
	}
}
