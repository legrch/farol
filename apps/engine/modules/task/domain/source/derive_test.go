package source

import "testing"

func TestEmptyFactsNameNoSource(t *testing.T) {
	var saved Saved
	if saved.Codex() || Derive(saved, 0, &Selection{}, false) != nil {
		t.Fatal("empty facts named a source")
	}
}
