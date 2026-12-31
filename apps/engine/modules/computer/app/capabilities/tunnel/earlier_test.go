package tunnel

import (
	"testing"
)

func TestAnEarlierClientIsSoughtInTheFolderBeforeTheHostIsNamed(t *testing.T) {
	var asked string
	c := New(Dependencies{Held: func(root string) bool { asked = root; return true }})
	c.Place("root", named{})
	if !c.Earlier() || asked != "root" {
		t.Fatal(asked)
	}
}
