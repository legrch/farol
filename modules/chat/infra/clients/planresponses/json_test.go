package planresponses

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/chat/app/services/inference"
)

func TestStrictJSONBoundary(t *testing.T) {
	for _, good := range []string{`{}`, `[]`, `{"type":"a","nested":{"type":"b"}}`, `{"text":"\ud83d\ude3e"}`, `{"text":"\\ud800"}`, `{"q":1,"Q":2}`} {
		if !validJSON([]byte(good)) {
			t.Fatalf("valid JSON rejected: %s", good)
		}
	}
	for _, bad := range []string{`{"a":1,"\u0061":2}`, `{"x":"\ud800"}`, `{"x":"\udfff"}`, `{"x":"\ud800\ud800"}`, `{} {}`, `{"x":"` + "\xff" + `"}`, strings.Repeat("[", maxJSONDepth+2) + "0" + strings.Repeat("]", maxJSONDepth+2)} {
		if validJSON([]byte(bad)) {
			t.Fatalf("ambiguous JSON accepted: %s", bad)
		}
	}
}

func TestExactCanonicalProtocolKeysRejectGoJSONAliases(t *testing.T) {
	prefix := created("r") + delta("summary")
	cases := map[string]string{
		"event_alias_collision":          `{"type":"error","Type":"response.completed","response":{"id":"r","status":"completed"}}`,
		"event_alias_only":               `{"Type":"response.completed","response":{"id":"r","status":"completed"}}`,
		"response_id_alias":              `{"type":"response.completed","response":{"id":"foreign","ID":"r","status":"completed"}}`,
		"response_status_alias":          `{"type":"response.completed","response":{"id":"r","status":"failed","Status":"completed"}}`,
		"unicode_status_alias_collision": `{"type":"response.completed","response":{"id":"r","status":"failed","ſtatus":"completed"}}`,
		"unicode_status_alias_only":      `{"type":"response.completed","response":{"id":"r","ſtatus":"completed"}}`,
		"item_type_alias":                `{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"id":"m","type":"function_call","Type":"message","role":"assistant","content":[{"type":"output_text","text":"summary"}]}]}}`,
		"item_id_alias":                  `{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"id":"foreign","ID":"m","type":"message","role":"assistant","content":[{"type":"output_text","text":"summary"}]}]}}`,
		"item_status_alias":              `{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"id":"m","type":"message","role":"assistant","status":"incomplete","Status":"completed","content":[{"type":"output_text","text":"summary"}]}]}}`,
		"content_text_alias":             `{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"id":"m","type":"message","role":"assistant","content":[{"type":"output_text","text":"foreign","Text":"summary"}]}]}}`,
		"escaped_event_alias":            `{"type":"error","\u0054ype":"response.completed","response":{"id":"r","status":"completed"}}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			got := consume(context.Background(), strings.NewReader(prefix+"data: "+raw+"\n\n"))
			if got.State != inference.Unknown || got.Code != StreamInvalid || got.Text != "" {
				t.Fatalf("protocol alias accepted: %+v", got)
			}
		})
	}
	// Unicode folding matches Go's decoder, including non-ASCII simple-fold cycles.
	if foldJSONKey("status") != foldJSONKey("ſtatus") || foldJSONKey("key") != foldJSONKey("Key") {
		t.Fatal("Unicode simple folding mismatch")
	}
}
