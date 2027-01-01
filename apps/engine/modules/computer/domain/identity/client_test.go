package identity

import "testing"

func TestStoredClient(t *testing.T) {
	for raw, want := range map[string]Client{"": ChatGPT, "chatgpt": ChatGPT, "claude-local": ClaudeLocal} {
		got, ok := StoredClient(raw)
		if !ok || got != want || !got.Valid() {
			t.Fatal(raw, got)
		}
	}
	if _, ok := StoredClient("other"); ok || Client("").Valid() || ChatGPT.Stored() != "" || ClaudeLocal.Stored() != "claude-local" {
		t.Fatal("invalid client or unexpected stored spelling")
	}
}
