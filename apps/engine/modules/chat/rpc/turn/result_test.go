package turn

import (
	"encoding/json"
	"testing"

	chatv1 "github.com/legrch/farol/gen/chat/v1"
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
	picked := &chatv1.TurnSelection{Provider: "p", Alias: "a", AccountId: "c", ModelId: "m", Effort: "e", Mode: "o", ToolsEnabled: true, ConnectorId: "i", ConnectorGrantId: "g"}
	message := &chatv1.TurnResult{Handle: &chatv1.TurnHandle{HandleId: "h", Binding: &chatv1.TurnBinding{ProfileId: "profile", TaskEpoch: 1, TurnGeneration: 2}}, ConversationId: "conversation", UserTurnId: "user", ReplyId: "reply", ResultId: "result",
		Evidence: &chatv1.TurnEvidence{Requested: picked, Resolution: &chatv1.TurnResolution{Resolved: picked, ConfigSha256: "digest"}, ResolutionSource: "r", AdmissionSource: "unknown", ObservationSource: "unknown", EvidenceId: "evidence", PinnedSource: "pinned"},
		Phase:    "phase", Outcome: "outcome", Code: "code", Text: "text", Complete: true}
	got, err := json.Marshal(shown[wire.ChatResult](t, message))
	selection := `{"provider":"p","alias":"a","accountId":"c","modelId":"m","effort":"e","mode":"o","connectorId":"i","connectorGrantId":"g","toolsEnabled":true}`
	want := `{"handle":{"handleId":"h","binding":{"profileId":"profile","backendGeneration":"","ownerId":"","sessionId":"","taskId":"","taskEpoch":"1","participantId":"","turnId":"","operationId":"","turnGeneration":"2"}},"conversationId":"conversation","userTurnId":"user","replyId":"reply","resultId":"result","evidence":{"requested":` + selection +
		`,"resolution":{"requestedAlias":"","requestedExecutor":"","requestedEffort":"","requestedMode":"","configSHA256":"digest","translationId":"","resolved":` + selection + `},"resolutionSource":"r","admissionSource":"unknown","observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},"phase":"phase","outcome":"outcome","code":"code","text":"text","complete":true,"acknowledged":false}`
	if err != nil || string(got) != want {
		t.Fatal(string(got), err)
	}
}
