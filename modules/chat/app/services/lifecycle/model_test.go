package lifecycle

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/browser"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

func TestRefusalAfterDeltaRetainsIncompleteMessage(t *testing.T) {
	s, b, _, retained := conversationOwner(t)
	c, _ := createPrepared(t, s)
	ctx := context.Background()
	events := observations("user-1", "reply-1", "partial")
	events[2].Kind = browser.Refused
	b.events = events
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	result, err := c.Result(ctx)
	if err != nil || result.Complete || result.Outcome != string(turn.Refused) || result.Text != "partial" || string(retained.payload) != "partial" {
		t.Fatalf("partial=%+v %v", result, err)
	}
	frames, err := c.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var event struct {
		Type     string `json:"type"`
		Response struct {
			Status string `json:"status"`
			Output []struct {
				Status string `json:"status"`
			} `json:"output"`
		} `json:"response"`
	}
	if json.Unmarshal(frames[len(frames)-1].Data, &event) != nil || event.Type != "response.failed" || event.Response.Status != "failed" || len(event.Response.Output) != 1 || event.Response.Output[0].Status != "incomplete" {
		t.Fatalf("failure event=%+v", event)
	}
	if len(b.sent) != 1 {
		t.Fatal("refusal resent")
	}
}

func frameLines(t *testing.T, c *Conversation) string {
	t.Helper()
	frames, err := c.Events(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	lines := make([]string, len(frames))
	for i, f := range frames {
		lines[i] = string(f.Data)
	}
	return strings.Join(lines, "~")
}

// The Responses frames sent for a completed answer and for a refusal, one per
// "~".
func TestResponseFrameGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind browser.ObservationKind
		want string
	}{
		{"FramesCompleted", browser.Completed, `{"response":{"id":"resp-operation-1","model":"chatgpt","object":"response","output":[],"status":"in_progress"},"sequence_number":1,"type":"response.created"}~{"item":{"content":[],"id":"reply-1","role":"assistant","status":"in_progress","type":"message"},"output_index":0,"sequence_number":2,"type":"response.output_item.added"}~{"content_index":0,"item_id":"reply-1","output_index":0,"part":{"annotations":[],"text":"","type":"output_text"},"sequence_number":3,"type":"response.content_part.added"}~{"content_index":0,"delta":"a\u003cb\u003e\u0026c\u2028ж","item_id":"reply-1","output_index":0,"sequence_number":4,"type":"response.output_text.delta"}~{"content_index":0,"item_id":"reply-1","output_index":0,"sequence_number":5,"text":"a\u003cb\u003e\u0026c\u2028ж","type":"response.output_text.done"}~{"content_index":0,"item_id":"reply-1","output_index":0,"part":{"annotations":[],"text":"a\u003cb\u003e\u0026c\u2028ж","type":"output_text"},"sequence_number":6,"type":"response.content_part.done"}~{"item":{"content":[{"annotations":[],"text":"a\u003cb\u003e\u0026c\u2028ж","type":"output_text"}],"id":"reply-1","role":"assistant","status":"completed","type":"message"},"output_index":0,"sequence_number":7,"type":"response.output_item.done"}~{"response":{"id":"resp-operation-1","model":"chatgpt","object":"response","output":[{"content":[{"annotations":[],"text":"a\u003cb\u003e\u0026c\u2028ж","type":"output_text"}],"id":"reply-1","role":"assistant","status":"completed","type":"message"}],"status":"completed"},"sequence_number":8,"type":"response.completed"}`},
		{"FramesRefused", browser.Refused, `{"response":{"id":"resp-operation-1","model":"chatgpt","object":"response","output":[],"status":"in_progress"},"sequence_number":1,"type":"response.created"}~{"item":{"content":[],"id":"reply-1","role":"assistant","status":"in_progress","type":"message"},"output_index":0,"sequence_number":2,"type":"response.output_item.added"}~{"content_index":0,"item_id":"reply-1","output_index":0,"part":{"annotations":[],"text":"","type":"output_text"},"sequence_number":3,"type":"response.content_part.added"}~{"content_index":0,"delta":"a\u003cb\u003e\u0026c\u2028ж","item_id":"reply-1","output_index":0,"sequence_number":4,"type":"response.output_text.delta"}~{"response":{"error":{"code":"PROVIDER_REFUSED","message":"PROVIDER_REFUSED"},"id":"resp-operation-1","model":"chatgpt","object":"response","output":[{"content":[{"annotations":[],"text":"a\u003cb\u003e\u0026c\u2028ж","type":"output_text"}],"id":"reply-1","role":"assistant","status":"incomplete","type":"message"}],"status":"failed"},"sequence_number":5,"type":"response.failed"}`},
	} {
		s, b, _, _ := conversationOwner(t)
		c, _ := createPrepared(t, s)
		events := observations("user-1", "reply-1", "a<b>&c\u2028ж")
		events[2].Kind = tc.kind
		b.events = events
		if err := c.Send(context.Background(), 100); err != nil {
			t.Fatal(err)
		}
		observeOK(t, c)
		observeOK(t, c)
		observeOK(t, c)
		if got := frameLines(t, c); got != tc.want {
			t.Errorf("changed bytes: %s %s", tc.name, got)
		}
	}
}

// The frames of one external tool round and the continuation it opens.
func TestCallerFrameGoldenBytes(t *testing.T) {
	const want = `{"response":{"id":"resp-operation-1","model":"chatgpt","object":"response","output":[],"status":"in_progress"},"sequence_number":1,"type":"response.created"}~{"item":{"content":[],"id":"fixture-reply","role":"assistant","status":"in_progress","type":"message"},"output_index":0,"sequence_number":2,"type":"response.output_item.added"}~{"content_index":0,"item_id":"fixture-reply","output_index":0,"part":{"annotations":[],"text":"","type":"output_text"},"sequence_number":3,"type":"response.content_part.added"}~{"content_index":0,"delta":"useful before tool; ","item_id":"fixture-reply","output_index":0,"sequence_number":4,"type":"response.output_text.delta"}~{"content_index":0,"item_id":"fixture-reply","output_index":0,"sequence_number":5,"text":"useful before tool; ","type":"response.output_text.done"}~{"content_index":0,"item_id":"fixture-reply","output_index":0,"part":{"annotations":[],"text":"useful before tool; ","type":"output_text"},"sequence_number":6,"type":"response.content_part.done"}~{"item":{"content":[{"annotations":[],"text":"useful before tool; ","type":"output_text"}],"id":"fixture-reply","role":"assistant","status":"completed","type":"message"},"output_index":0,"sequence_number":7,"type":"response.output_item.done"}~{"item":{"arguments":"","call_id":"farol_call_6c1ff16c1610f3ed0123456789abcdef","id":"fc-fixture","name":"exec_command","namespace":"functions","type":"function_call"},"output_index":1,"sequence_number":8,"type":"response.output_item.added"}~{"delta":"{\"cmd\":\"\u003c\u0026\u003e ж\"}","item_id":"fc-fixture","output_index":1,"sequence_number":9,"type":"response.function_call_arguments.delta"}~{"arguments":"{\"cmd\":\"\u003c\u0026\u003e ж\"}","item_id":"fc-fixture","output_index":1,"sequence_number":10,"type":"response.function_call_arguments.done"}~{"item":{"arguments":"{\"cmd\":\"\u003c\u0026\u003e ж\"}","call_id":"farol_call_6c1ff16c1610f3ed0123456789abcdef","id":"fc-fixture","name":"exec_command","namespace":"functions","status":"completed","type":"function_call"},"output_index":1,"sequence_number":11,"type":"response.output_item.done"}~{"response":{"id":"resp-operation-1","model":"chatgpt","object":"response","output":[{"content":[{"annotations":[],"text":"useful before tool; ","type":"output_text"}],"id":"fixture-reply","role":"assistant","status":"completed","type":"message"},{"arguments":"{\"cmd\":\"\u003c\u0026\u003e ж\"}","call_id":"farol_call_6c1ff16c1610f3ed0123456789abcdef","id":"fc-fixture","name":"exec_command","namespace":"functions","status":"completed","type":"function_call"}],"status":"completed"},"sequence_number":12,"type":"response.completed"}~{"response":{"id":"resp-operation-1-1","model":"chatgpt","object":"response","output":[],"status":"in_progress"},"sequence_number":13,"type":"response.created"}`
	s, c, _, _, _, scope := relayRunning(t)
	r := callerRequest(t, s, scope)
	namespace := "functions"
	r.Call.Namespace, r.Call.Arguments = &namespace, `{"cmd":"<&> ж"}`
	call, err := c.BeginCallerTool(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if err := call.ClaimDispatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := call.AcceptOutput(context.Background(), callerInput(r, `"done"`)); err != nil {
		t.Fatal(err)
	}
	if got := frameLines(t, c); got != want {
		t.Fatalf("changed bytes: FramesCaller %s", got)
	}
}

// The frames that follow a returned tool call: the second round's ids, the
// message that holds only the text after the call, and its two endings.
func TestCallerSecondRoundFrameGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind browser.ObservationKind
		text string
		want string
	}{
		{"SecondRoundCompleted", browser.Completed, "continued", `{"item":{"content":[],"id":"fixture-reply-round-1","role":"assistant","status":"in_progress","type":"message"},"output_index":0,"sequence_number":14,"type":"response.output_item.added"}~{"content_index":0,"item_id":"fixture-reply-round-1","output_index":0,"part":{"annotations":[],"text":"","type":"output_text"},"sequence_number":15,"type":"response.content_part.added"}~{"content_index":0,"delta":"continued","item_id":"fixture-reply-round-1","output_index":0,"sequence_number":16,"type":"response.output_text.delta"}~{"content_index":0,"item_id":"fixture-reply-round-1","output_index":0,"sequence_number":17,"text":"continued","type":"response.output_text.done"}~{"content_index":0,"item_id":"fixture-reply-round-1","output_index":0,"part":{"annotations":[],"text":"continued","type":"output_text"},"sequence_number":18,"type":"response.content_part.done"}~{"item":{"content":[{"annotations":[],"text":"continued","type":"output_text"}],"id":"fixture-reply-round-1","role":"assistant","status":"completed","type":"message"},"output_index":0,"sequence_number":19,"type":"response.output_item.done"}~{"response":{"id":"resp-operation-1-1","model":"chatgpt","object":"response","output":[{"content":[{"annotations":[],"text":"continued","type":"output_text"}],"id":"fixture-reply-round-1","role":"assistant","status":"completed","type":"message"}],"status":"completed"},"sequence_number":20,"type":"response.completed"}`},
		{"SecondRoundRefused", browser.Refused, "", `{"response":{"error":{"code":"PROVIDER_REFUSED","message":"PROVIDER_REFUSED"},"id":"resp-operation-1-1","model":"chatgpt","object":"response","output":[],"status":"failed"},"sequence_number":14,"type":"response.failed"}`},
	} {
		s, c, b, _, _, scope := relayRunning(t)
		r := callerRequest(t, s, scope)
		call := callerBegin(t, c, r)
		out := callerAccept(t, call, r)
		if err := call.AcknowledgeReturn(context.Background(), callerAck(r, out)); err != nil {
			t.Fatal(err)
		}
		seen, err := c.Events(context.Background(), 0)
		if err != nil {
			t.Fatal(err)
		}
		b.events = b.events[:2]
		if tc.text != "" {
			b.events = append(b.events, browser.Observation{Kind: browser.AnswerDelta, UserTurnID: scope.UserTurnID, ReplyID: scope.ReplyID, SegmentID: "after-tool", Text: tc.text})
		}
		b.events = append(b.events, browser.Observation{Kind: tc.kind, UserTurnID: scope.UserTurnID, ReplyID: scope.ReplyID})
		observeOK(t, c)
		observeOK(t, c)
		frames, err := c.Events(context.Background(), uint64(len(seen)))
		if err != nil {
			t.Fatal(err)
		}
		lines := make([]string, len(frames))
		for i, f := range frames {
			lines[i] = string(f.Data)
		}
		if got := strings.Join(lines, "~"); got != tc.want {
			t.Errorf("changed bytes: %s %s", tc.name, got)
		}
	}
}
