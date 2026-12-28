package folder

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestNamesAreVersion4(t *testing.T) {
	first, second := NewID(), NewID()
	if !rules.Identifier(first) || !rules.Identifier(second) || first == second {
		t.Fatal(first, second)
	}
}
