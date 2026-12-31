package owner

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
)

func TestJoinedIsExactlyTheOwnersRoot(t *testing.T) {
	o := composed(t)
	if !o.Joined(o.ID) || o.Joined(mutation.RootOf(&root{"root"})) || o.Joined(mutation.RootID{}) {
		t.Fatal("joined")
	}
	var absent *Capability
	if absent.Joined(o.ID) || absent.Joined(mutation.RootID{}) {
		t.Fatal("an absent owner is joined")
	}
}
