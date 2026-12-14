package desktop

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestDecodeReadAdmitsOnlyStrictClosedReads(t *testing.T) {
	var ok wire.ChatArchiveListRequest
	if !DecodeRead(Request{Body: json.RawMessage(`{"after":""}`)}, "ChatArchiveListRequest", &ok) || ok.After != "" {
		t.Fatal("valid read refused")
	}
	cursor := strings.Repeat("a", 64)
	if !DecodeRead(Request{Body: json.RawMessage(`{"after":"` + cursor + `"}`)}, "ChatArchiveListRequest", &ok) || ok.After != cursor {
		t.Fatal("valid cursor not decoded")
	}
	for name, tc := range map[string]struct {
		body      string
		operation string
		shape     string
	}{
		"operation id":   {`{"after":""}`, "effect", "ChatArchiveListRequest"},
		"duplicate key":  {`{"after":"","after":""}`, "", "ChatArchiveListRequest"},
		"unknown field":  {`{"after":"","ownerId":"other"}`, "", "ChatArchiveListRequest"},
		"wrong type":     {`{"after":1}`, "", "ChatArchiveListRequest"},
		"trailing value": {`{"after":""} {}`, "", "ChatArchiveListRequest"},
		"missing field":  {`{}`, "", "ChatArchiveListRequest"},
		"array":          {`[]`, "", "ChatArchiveListRequest"},
		"empty body":     {``, "", "ChatArchiveListRequest"},
		"other shape":    {`{"after":""}`, "", "ChatArchiveReadRequest"},
		"unknown shape":  {`{"after":""}`, "", "NoSuchShape"},
	} {
		t.Run(name, func(t *testing.T) {
			var value wire.ChatArchiveListRequest
			value.After = "untouched"
			if DecodeRead(Request{Body: json.RawMessage(tc.body), OperationID: tc.operation}, tc.shape, &value) {
				t.Fatal("refused read admitted")
			}
			if value.After != "untouched" {
				t.Fatal("refused body was decoded")
			}
		})
	}
}

func TestInvalidRequestIsTheClosedRefusal(t *testing.T) {
	out, err := InvalidRequest()
	if err != nil || out == nil || !reflect.DeepEqual(*out, Outcome{Status: "refused", Code: "invalid_ingress_request"}) {
		t.Fatal("invalid request outcome changed", out, err)
	}
	again, _ := InvalidRequest()
	if again == out {
		t.Fatal("refusal outcome is shared between callers")
	}
}
