package source

import "testing"

func TestEmptyFactsNameNoSource(t *testing.T) {
	var saved Saved
	if saved.Codex() || saved.Read() != nil || Derive(saved, 0, &Selection{}, false) != nil {
		t.Fatal("empty facts named a source")
	}
	saved = Saved{Reachable: "reachable", Route: map[string]any{"observeThreadId": "thread", "observeTurnId": "turn"}}
	if read := saved.Read(); read == nil || *read != (ReadReference{ThreadID: "thread", TurnID: "turn"}) {
		t.Fatal(read)
	}
	saved.OutcomeUnknown = true
	if saved.Read() != nil {
		t.Fatal("read of an unknown outcome")
	}
}
