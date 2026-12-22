package codec

import (
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
)

func TestResponseEventBytes(t *testing.T) {
	message := &capability.ResponseMessage{ID: "message", Status: "state", Text: "<text>"}
	namespace, none := "space", ""
	call := &capability.ResponseCall{ItemID: "item", CallID: "call", Name: "name", Namespace: &namespace, Arguments: "{}", Completed: true}
	full := &capability.ResponseSnapshot{ID: "response", Model: "model", Status: "status", Message: message, Call: call, ErrorCode: "CODE"}
	const part = `{"annotations":[],"text":"\u003ctext\u003e","type":"output_text"}`
	const messageJSON = `{"content":[` + part + `],"id":"message","role":"assistant","status":"state","type":"message"}`
	const callJSON = `{"arguments":"{}","call_id":"call","id":"item","name":"name","namespace":"space","status":"completed","type":"function_call"}`
	for name, tc := range map[string]struct {
		event capability.ResponseEvent
		want  string
	}{
		"failed": {capability.ResponseEvent{Type: "response.failed", Sequence: 9, Response: full},
			`{"response":{"error":{"code":"CODE","message":"CODE"},"id":"response","model":"model","object":"response","output":[` + messageJSON + `,` + callJSON + `],"status":"status"},"sequence_number":9,"type":"response.failed"}`},
		"completed": {capability.ResponseEvent{Type: "response.completed", Sequence: 9, Response: full},
			`{"response":{"id":"response","model":"model","object":"response","output":[` + messageJSON + `,` + callJSON + `],"status":"status"},"sequence_number":9,"type":"response.completed"}`},
		"created": {capability.ResponseEvent{Type: "response.created", Sequence: 1, Response: &capability.ResponseSnapshot{}},
			`{"response":{"id":"","model":"","object":"response","output":[],"status":""},"sequence_number":1,"type":"response.created"}`},
		"message": {capability.ResponseEvent{Type: "response.output_item.done", Sequence: 2, Message: message},
			`{"item":` + messageJSON + `,"output_index":0,"sequence_number":2,"type":"response.output_item.done"}`},
		"empty message": {capability.ResponseEvent{Type: "response.output_item.added", Sequence: 2, Message: &capability.ResponseMessage{ID: "message", Status: "state"}},
			`{"item":{"content":[],"id":"message","role":"assistant","status":"state","type":"message"},"output_index":0,"sequence_number":2,"type":"response.output_item.added"}`},
		"call": {capability.ResponseEvent{Type: "response.output_item.done", Sequence: 3, Call: call},
			`{"item":` + callJSON + `,"output_index":1,"sequence_number":3,"type":"response.output_item.done"}`},
		"opening call": {capability.ResponseEvent{Type: "response.output_item.added", Sequence: 3, Call: &capability.ResponseCall{ItemID: "item", CallID: "call", Name: "name"}},
			`{"item":{"arguments":"","call_id":"call","id":"item","name":"name","type":"function_call"},"output_index":1,"sequence_number":3,"type":"response.output_item.added"}`},
		"empty namespace": {capability.ResponseEvent{Type: "response.output_item.added", Sequence: 3, Call: &capability.ResponseCall{Namespace: &none}},
			`{"item":{"arguments":"","call_id":"","id":"","name":"","namespace":"","type":"function_call"},"output_index":1,"sequence_number":3,"type":"response.output_item.added"}`},
		"part added": {capability.ResponseEvent{Type: "response.content_part.added", Sequence: 4, ItemID: "item"},
			`{"content_index":0,"item_id":"item","output_index":0,"part":{"annotations":[],"text":"","type":"output_text"},"sequence_number":4,"type":"response.content_part.added"}`},
		"part done": {capability.ResponseEvent{Type: "response.content_part.done", Sequence: 4, ItemID: "item", Text: "<text>"},
			`{"content_index":0,"item_id":"item","output_index":0,"part":` + part + `,"sequence_number":4,"type":"response.content_part.done"}`},
		"delta": {capability.ResponseEvent{Type: "response.output_text.delta", Sequence: 5, ItemID: "item", Text: "text"},
			`{"content_index":0,"delta":"text","item_id":"item","output_index":0,"sequence_number":5,"type":"response.output_text.delta"}`},
		"text done": {capability.ResponseEvent{Type: "response.output_text.done", Sequence: 6, ItemID: "item"},
			`{"content_index":0,"item_id":"item","output_index":0,"sequence_number":6,"text":"","type":"response.output_text.done"}`},
		"arguments delta": {capability.ResponseEvent{Type: "response.function_call_arguments.delta", Sequence: 7, ItemID: "item", Text: "{}"},
			`{"delta":"{}","item_id":"item","output_index":1,"sequence_number":7,"type":"response.function_call_arguments.delta"}`},
		"arguments done": {capability.ResponseEvent{Type: "response.function_call_arguments.done", Sequence: 8, ItemID: "item", Text: "{}"},
			`{"arguments":"{}","item_id":"item","output_index":1,"sequence_number":8,"type":"response.function_call_arguments.done"}`},
	} {
		if raw, err := (Lifecycle{}).Frame(tc.event); err != nil || string(raw) != tc.want {
			t.Errorf("%s: changed bytes: %v\n got %s", name, err, raw)
		}
	}
	for _, event := range []capability.ResponseEvent{{Type: "response.created"}, {Type: "response.completed"}, {Type: "response.failed"}, {Type: "response.output_item.added"}, {Type: "response.output_item.done"}, {Type: "other", Response: full}} {
		if raw, err := (Lifecycle{}).Frame(event); err == nil || raw != nil {
			t.Errorf("incomplete event written: %s", raw)
		}
	}
}
