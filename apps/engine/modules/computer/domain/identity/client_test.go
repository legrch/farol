package identity

import "testing"

func TestStoredClient(t *testing.T) {
	for raw, want := range map[string]Client{
		"":             ChatGPT,
		"claude-local": ClaudeLocal,
	} {
		got, ok := StoredClient(raw)
		if !ok || got != want || !got.Valid() {
			t.Fatal(raw, got)
		}
	}
	// ChatGPT has one stored spelling: the absent one.
	if _, ok := StoredClient("chatgpt"); ok {
		t.Fatal("accepted a second spelling of ChatGPT")
	}
	if _, ok := StoredClient("other"); ok || Client("").Valid() || ChatGPT.Stored() != "" || ClaudeLocal.Stored() != "claude-local" {
		t.Fatal("invalid client or unexpected stored spelling")
	}
}
