package mutation

import (
	"strings"
	"testing"
)

// An edit is known by the number of texts it replaced.
func TestAReceiptOfAnotherEditIsNoResult(t *testing.T) {
	before := strings.Repeat("a", 64)
	edit := Edit{
		RelativePath:   "note.md",
		ExpectedSHA256: before,
		Edits: []TextEdit{{
			OldText: "one",
			NewText: "1",
		}, {
			OldText: "two",
			NewText: "2",
		}},
	}
	for count, want := range map[uint32]bool{
		1: false,
		2: true,
		3: false,
	} {
		if got := resultMatches(edit, Receipt{
			Operation:    EditKind,
			Replacements: count,
			BeforeSHA256: &before,
			AfterSHA256:  before,
		}); got != want {
			t.Error(count, got)
		}
	}
}
