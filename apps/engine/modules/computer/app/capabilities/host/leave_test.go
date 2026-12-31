package host

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

func TestAKindIsUnderWayWhileAnyEntryOfItIs(t *testing.T) {
	c := open(t)
	c.Enter("one", host.ChatTask)
	c.Enter("two", host.CodexTask)
	c.Enter("three", host.CodexTask)
	if got := c.Facts(); !got.Task || got.Editing {
		t.Fatalf("%+v", got)
	}
	c.Leave("one")
	c.Leave("two")
	if !c.Facts().Task {
		t.Fatal("one task is left")
	}
	c.Leave("three")
	c.Leave("three")
	c.Leave("never entered")
	c.Enter("edit", host.Edit)
	if got := c.Facts(); got.Task || !got.Editing {
		t.Fatalf("%+v", got)
	}
}
