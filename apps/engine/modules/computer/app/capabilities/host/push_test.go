package host

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

func TestOnlyANewerPushChangesAnything(t *testing.T) {
	c := New(confirmed{})
	if !c.Push(5, host.Snapshot{Fresh: true}) {
		t.Fatal("first push")
	}
	for _, counter := range []uint64{5, 4, 0} {
		if c.Push(counter, host.Snapshot{
			Quit:        true,
			Configuring: true,
		}) {
			t.Fatal("taken", counter)
		}
	}
	got := c.Facts()
	if got.Closed || got.Configuring || !got.Fresh {
		t.Fatalf("%+v", got)
	}
	if !c.Push(6, host.Snapshot{Configuring: true}) {
		t.Fatal("newer")
	}
	if got := c.Facts(); !got.Configuring || got.Fresh {
		t.Fatalf("%+v", got)
	}
}
