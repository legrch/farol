package codec

import (
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
)

func TestCallerArgumentsAreOneObject(t *testing.T) {
	c := Lifecycle{}
	for _, valid := range []string{`{}`, ` {"a":null,"a":1} `} {
		if !c.Object(valid) {
			t.Errorf("%q refused", valid)
		}
	}
	for _, invalid := range []string{``, `null`, `[]`, `"x"`, `1`, `true`, `{`, `{}{}`, `{"a":}`, `{} x`} {
		if c.Object(invalid) {
			t.Errorf("%q accepted", invalid)
		}
	}
}

// Only the escapes Go adds are undone; a literal backslash-u stays escaped.
func TestCallerIdentityBytes(t *testing.T) {
	scope := peer.CallerScope{SessionID: "<>&\u2028\u2029\\u003c😀\"\n\u0001", ThreadID: "thread", TurnID: "turn", RootTurnID: "root", Model: "model"}
	const want = "{\"rootTurnId\":\"root\",\"sessionId\":\"<>&\u2028\u2029\\\\u003c😀\\\"\\n\\u0001\",\"threadId\":\"thread\",\"turnId\":\"turn\"}"
	if raw := (Lifecycle{}).CallerIdentity(scope); string(raw) != want {
		t.Fatalf("changed bytes: %q", raw)
	}
}

func TestCallerOutputText(t *testing.T) {
	c := Lifecycle{}
	for raw, want := range map[string]string{
		`""`: "", `"text"`: "text", `"\ud83d\ude00\n\\"`: "😀\n\\", `[]`: "",
		`[{"type":"input_text","text":"a"},{"type":"output_text","text":"b","extra":1},{"type":"text","text":"c"}]`: "a\nb\nc",
	} {
		if got, ok := c.CallerOutput([]byte(raw)); !ok || got != want {
			t.Errorf("%s: %q %v", raw, got, ok)
		}
	}
	for _, raw := range []string{``, `"`, `"a""b"`, `null`, `1`, `{}`, `{"type":"text","text":"a"}`, `["a"]`, `[{"type":"image","text":"a"}]`, `[{"type":"text"}]`, `[{"type":"text","text":1}]`, `[{"text":"a"}]`,
		`"\ud800"`, `"\udc00"`, `"\ud800x"`, `"\ud800\n"`, `"\ud800\u0041"`} {
		if got, ok := c.CallerOutput([]byte(raw)); ok || got != "" {
			t.Errorf("%s accepted: %q", raw, got)
		}
	}
}
