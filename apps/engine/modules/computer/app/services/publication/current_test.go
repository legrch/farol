package publication

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

func (g *announcedGate) Lock() {
	g.once.Do(func() { close(g.entering) })
	g.Mutex.Lock()
}

func TestKnownFenceIsAbsentWithoutARecord(t *testing.T) {
	var absent *Known
	if fence, published := absent.Fence(); published || fence != "" {
		t.Fatal(fence, published)
	}
	if fence, published := (&Known{Publication: wire.Publication{Fence: "7"}}).Fence(); !published || fence != "7" {
		t.Fatal(fence, published)
	}
	if fence, published := (&Known{}).Fence(); !published || fence != "" {
		t.Fatal("a record without a fence is still a record", fence, published)
	}
}

// The selection is read through a record that may not exist.
func TestCarriedIsTheRecordsSelection(t *testing.T) {
	var absent *Known
	task := &struct{ name string }{"task"}
	if absent.Carried() != nil || (&Known{}).Carried() != nil || (&Known{Task: task}).Carried() != any(task) {
		t.Fatal("selection crossed", absent.Carried())
	}
}
