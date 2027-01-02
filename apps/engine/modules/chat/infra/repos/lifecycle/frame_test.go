package lifecycle

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

func TestResponseEventBytes(t *testing.T) {
	message := &stream.ResponseMessage{
		ID:     "message",
		Status: "state",
		Text:   "<text>",
	}
	full := &stream.ResponseSnapshot{
		ID:        "response",
		Model:     "model",
		Status:    "status",
		Message:   message,
		ErrorCode: "CODE",
	}
	const part = `{"annotations":[],"text":"\u003ctext\u003e","type":"output_text"}`
	const messageJSON = `{"content":[` + part + `],"id":"message","role":"assistant","status":"state","type":"message"}`
	for name, tc := range map[string]struct {
		event stream.ResponseEvent
		want  string
	}{
		"failed": {stream.ResponseEvent{
			Type:     "response.failed",
			Sequence: 9,
			Response: full,
		},
			`{"response":{"error":{"code":"CODE","message":"CODE"},"id":"response","model":"model","object":"response","output":[` + messageJSON + `],"status":"status"},"sequence_number":9,"type":"response.failed"}`},
		"completed": {stream.ResponseEvent{
			Type:     "response.completed",
			Sequence: 9,
			Response: full,
		},
			`{"response":{"id":"response","model":"model","object":"response","output":[` + messageJSON + `],"status":"status"},"sequence_number":9,"type":"response.completed"}`},
		"created": {stream.ResponseEvent{
			Type:     "response.created",
			Sequence: 1,
			Response: &stream.ResponseSnapshot{},
		},
			`{"response":{"id":"","model":"","object":"response","output":[],"status":""},"sequence_number":1,"type":"response.created"}`},
		"message": {stream.ResponseEvent{
			Type:     "response.output_item.done",
			Sequence: 2,
			Message:  message,
		},
			`{"item":` + messageJSON + `,"output_index":0,"sequence_number":2,"type":"response.output_item.done"}`},
		"empty message": {stream.ResponseEvent{
			Type:     "response.output_item.added",
			Sequence: 2,
			Message: &stream.ResponseMessage{
				ID:     "message",
				Status: "state",
			},
		},
			`{"item":{"content":[],"id":"message","role":"assistant","status":"state","type":"message"},"output_index":0,"sequence_number":2,"type":"response.output_item.added"}`},
		"part added": {stream.ResponseEvent{
			Type:     "response.content_part.added",
			Sequence: 4,
			ItemID:   "item",
		},
			`{"content_index":0,"item_id":"item","output_index":0,"part":{"annotations":[],"text":"","type":"output_text"},"sequence_number":4,"type":"response.content_part.added"}`},
		"part done": {stream.ResponseEvent{
			Type:     "response.content_part.done",
			Sequence: 4,
			ItemID:   "item",
			Text:     "<text>",
		},
			`{"content_index":0,"item_id":"item","output_index":0,"part":` + part + `,"sequence_number":4,"type":"response.content_part.done"}`},
		"delta": {stream.ResponseEvent{
			Type:     "response.output_text.delta",
			Sequence: 5,
			ItemID:   "item",
			Text:     "text",
		},
			`{"content_index":0,"delta":"text","item_id":"item","output_index":0,"sequence_number":5,"type":"response.output_text.delta"}`},
		"text done": {stream.ResponseEvent{
			Type:     "response.output_text.done",
			Sequence: 6,
			ItemID:   "item",
		},
			`{"content_index":0,"item_id":"item","output_index":0,"sequence_number":6,"text":"","type":"response.output_text.done"}`},
	} {
		if raw, err := (Codec{}).EncodeFrame(tc.event); err != nil || string(raw) != tc.want {
			t.Errorf("%s: changed bytes: %v\n got %s", name, err, raw)
		}
	}
	for _, event := range []stream.ResponseEvent{{Type: "response.created"}, {Type: "response.completed"}, {Type: "response.failed"}, {Type: "response.output_item.added"}, {Type: "response.output_item.done"}, {
		Type:     "other",
		Response: full,
	}} {
		if raw, err := (Codec{}).EncodeFrame(event); err == nil || raw != nil {
			t.Errorf("incomplete event written: %s", raw)
		}
	}
}
