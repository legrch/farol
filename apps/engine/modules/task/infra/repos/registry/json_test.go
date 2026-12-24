package registry

import (
	"reflect"
	"testing"
)

// The expectations are what Node's Buffer.toString("utf8") gives.
func TestDecodesUTF8AsNodeDoes(t *testing.T) {
	const bad = "\ufffd"
	for input, want := range map[string]string{
		"plain \u00e9 \U0001f600 \ufffd": "plain \u00e9 \U0001f600 \ufffd",
		"a\xffb":                         "a" + bad + "b",
		"\xe2\x80b":                      bad + "b",
		"\xf0\x9f\x98":                   bad,
		"\xed\xa0\x80":                   bad + bad + bad,
		"\xc0\xaf":                       bad + bad,
		"\xe0\x80\x80":                   bad + bad + bad,
		"\xf0\x80\x80":                   bad + bad + bad,
		"\xf4\x90\x80\x80":               bad + bad + bad + bad,
		"\xf4\x8f\xbf":                   bad,
		"\xc2\xc2\x80":                   bad + "\u0080",
		"\x80\x80":                       bad + bad,
	} {
		if got := string(text([]byte(input))); got != want {
			t.Errorf("%q: %q, want %q", input, got, want)
		}
	}
}

func TestParsesAsJSONParseDoes(t *testing.T) {
	got, ok := parse([]byte(" {\"a\": [1.0, -0, 1e2, true, false, null, {}, []], \"b\": 1, \"b\": \"last\"," +
		` "\u0063": "\"\\\/\b\f\n\r\t\u0041\ud83d\ude00", "d": "\ud800|\udc00|\ud800\u0041|\ud800\ud800\udc00"}` + "\r\n"))
	want := map[string]any{
		"a": []any{number("1.0"), number("-0"), number("1e2"), true, false, nil, map[string]any{}, []any{}},
		"b": "last",
		"c": "\"\\/\b\f\n\r\tA\U0001f600",
		// A lone half stays, in three bytes; a whole pair is one character.
		"d": "\xed\xa0\x80|\xed\xb0\x80|\xed\xa0\x80A|\xed\xa0\x80\U00010000",
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %#v", ok, got)
	}
	for _, refused := range []string{
		"", "\xef\xbb\xbf{}", "{} {}", "{\"a\":1,}", "[01]", "\u00a0{}", "{}\x00", "\"a\tb\"", "[+1]", "NaN", "\"\\x\"",
		"\"\\u12\"",
	} {
		if value, ok := parse([]byte(refused)); ok {
			t.Errorf("%q accepted as %#v", refused, value)
		}
	}
}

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
