package host

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

// The answer to an entry may be lost: asked again it is the same entry, even
// after admission closed.
func TestTheSameOperationIsTheSameEntry(t *testing.T) {
	c := open(t)
	for range 2 {
		if got := c.Enter("one", host.ChatTask); got != host.Recorded {
			t.Fatal(got)
		}
	}
	if got := c.Enter("one", host.Edit); got != host.Conflict {
		t.Fatal(got)
	}
	c.Push(2, host.Snapshot{Quit: true})
	if got := c.Enter("one", host.ChatTask); got != host.Recorded {
		t.Fatal(got)
	}
	if got := c.Enter("two", host.ChatTask); got != host.Closed {
		t.Fatal(got)
	}
	c.Leave("one")
	if c.Facts().Task {
		t.Fatal("entered twice")
	}
}

func TestNothingEntersWhileAQuietStands(t *testing.T) {
	c := open(t)
	first, _ := c.Quiet()
	second, _ := c.Quiet()
	for _, kind := range []host.Kind{host.ChatTask, host.CodexTask, host.Edit} {
		if got := c.Enter("one", kind); got != host.Busy {
			t.Fatal(got)
		}
	}
	if got := c.Facts(); got.Task || got.Editing {
		t.Fatalf("a busy entry entered: %+v", got)
	}
	first()
	first()
	if got := c.Enter("one", host.ChatTask); got != host.Busy {
		t.Fatal("one release ended two quiets", got)
	}
	second()
	if got := c.Enter("one", host.ChatTask); got != host.Recorded {
		t.Fatal(got)
	}
}
