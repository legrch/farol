package lifecycle

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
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
