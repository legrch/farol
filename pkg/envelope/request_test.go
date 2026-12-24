package envelope

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// cursorBody is the body of the one-field shape these tests decode.
type cursorBody struct {
	After string `json:"after"`
}

func TestDecodeReadAdmitsOnlyStrictClosedReads(t *testing.T) {
	var ok cursorBody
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
			var value cursorBody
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

func TestDecodeBodyAdmitsOnlyStrictClosedBodies(t *testing.T) {
	cursor := strings.Repeat("a", 64)
	for name, tc := range map[string]struct {
		body  string
		shape string
		ok    bool
	}{
		"valid":          {`{"after":"` + cursor + `"}`, "ChatArchiveListRequest", true},
		"duplicate key":  {`{"after":"","after":""}`, "ChatArchiveListRequest", false},
		"trailing value": {`{"after":""} {}`, "ChatArchiveListRequest", false},
		"unknown field":  {`{"after":"","ownerId":"other"}`, "ChatArchiveListRequest", false},
		"wrong shape":    {`{"after":""}`, "ChatArchiveReadRequest", false},
		"unknown shape":  {`{"after":""}`, "NoSuchShape", false},
		"empty body":     {``, "ChatArchiveListRequest", false},
	} {
		t.Run(name, func(t *testing.T) {
			var value cursorBody
			value.After = "untouched"
			err := DecodeBody(Request{Body: json.RawMessage(tc.body)}, tc.shape, &value)
			if (err == nil) != tc.ok {
				t.Fatalf("DecodeBody error = %v, want ok=%v", err, tc.ok)
			}
			if !tc.ok && value.After != "untouched" {
				t.Fatal("refused body was decoded")
			}
			if tc.ok && value.After != cursor {
				t.Fatal("valid body not decoded")
			}
		})
	}
}

func TestDecodeBodyIgnoresOperationIdentity(t *testing.T) {
	var value cursorBody
	if err := DecodeBody(Request{OperationID: "effect", Body: json.RawMessage(`{"after":""}`)}, "ChatArchiveListRequest", &value); err != nil {
		t.Fatal("operation identity must stay the caller's concern", err)
	}
}
