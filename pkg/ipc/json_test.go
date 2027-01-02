package ipc

import (
	"bytes"
	"testing"
)

func TestStrictJSON(t *testing.T) {
	for _, data := range [][]byte{[]byte(`{"id":"a","id":"b"}`), []byte(`{"a":{"x":1,"x":2}}`), []byte(`{} {}`), []byte(`{"text":"` + string([]byte{0xff}) + `"}`), []byte(`[` + string(bytes.Repeat([]byte("["), 33)) + `]`)} {
		if ValidateJSON(data) == nil {
			t.Fatalf("accepted %q", data)
		}
	}
	if err := ValidateJSON([]byte(`{"text":"Лампа 🪔","bytes":"18446744073709551615"}`)); err != nil {
		t.Fatal(err)
	}
}

func TestEscapedUnicodeScalars(t *testing.T) {
	for _, raw := range []string{`{"path":"\ud800.md"}`, `{"path":"\udc00.md"}`, `{"path":"\ud800x\udc00"}`, `{"\ud800":"value"}`, `{"x":"\"\ud800"}`, `{"x":"\"\udc00"}`, `{"\"\ud800":"value"}`} {
		if ValidateJSON([]byte(raw)) == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`{"path":"\ud83c\udf0a.md"}`, `{"path":"\ufffd.md"}`, `{"path":"\\ud800.md"}`, `{"x":"\"\ud83c\udf0a"}`, `{"x":"\\\"\ufffd"}`, `{"\"key":"value"}`} {
		if err := ValidateJSON([]byte(raw)); err != nil {
			t.Fatalf("refused %s: %v", raw, err)
		}
	}
}

// The expected text is what Node answers for JSON.stringify of the same value.
func TestStringifyWritesAsJavaScriptDoes(t *testing.T) {
	got, err := Stringify(struct {
		A string  `json:"a"`
		B *string `json:"b"`
		C int     `json:"c"`
	}{
		A: "<&>\u2028\u2029\\u2028\"\n\x01\x7f é",
		C: 7,
	})
	want := "{\"a\":\"<&>\u2028\u2029\\\\u2028\\\"\\n\\u0001\x7f é\",\"b\":null,\"c\":7}"
	if err != nil || string(got) != want {
		t.Fatalf("%q %v, want %q", got, err, want)
	}
}
