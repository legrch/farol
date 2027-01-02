package source

import (
	"strings"
	"testing"
)

func TestSelectionIsValidOnlyInTheSavedForm(t *testing.T) {
	saved := Selection{
		Harness:      "codex",
		ModelAlias:   "preferred",
		Model:        "model",
		ConfigSHA256: strings.Repeat("f", 64),
	}
	if !saved.Valid() || (*Selection)(nil).Valid() {
		t.Fatal("saved form")
	}
	saved.Harness = "other"
	if saved.Valid() {
		t.Fatal("another harness")
	}
}
