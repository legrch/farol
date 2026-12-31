package host

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

func TestAnEditIsEnteredUntilItIsLeft(t *testing.T) {
	c := open(t)
	leave, entered := c.EnterEdit("one")
	if !entered || !c.Facts().Editing {
		t.Fatal(entered, c.Facts())
	}
	leave()
	if c.Facts().Editing {
		t.Fatal("not left")
	}
	c.Push(2, host.Snapshot{Quit: true})
	if leave, entered := c.EnterEdit("two"); entered || leave != nil {
		t.Fatal("entered after Quit")
	}
}
