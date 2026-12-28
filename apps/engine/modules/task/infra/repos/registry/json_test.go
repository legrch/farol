package registry

import "testing"

func TestWritesAsJSONStringifyDoes(t *testing.T) {
	value := fields{
		{"text", "\"\\/<>&\u2028\u2029\x00\x01\b\f\n\r\t\x1f\x7f\u00e9\ud7ff\ue000\xed\xa0\x80\xed\xbf\xbf\U0001f600"},
		{"list", []any{uint64(0), true, false, nil}},
		{"empty", []any{}},
		{"object", fields{{"a", "b"}}},
	}
	want := "{\n  \"text\": \"\\\"\\\\/<>&\u2028\u2029\\u0000\\u0001\\b\\f\\n\\r\\t\\u001f\x7f\u00e9\ud7ff\ue000\\ud800\\udfff\U0001f600\",\n" +
		"  \"list\": [\n    0,\n    true,\n    false,\n    null\n  ],\n  \"empty\": [],\n  \"object\": {\n    \"a\": \"b\"\n  }\n}"
	if got := string(write(nil, value, "")); got != want {
		t.Fatalf("%q\n%q", got, want)
	}
}
