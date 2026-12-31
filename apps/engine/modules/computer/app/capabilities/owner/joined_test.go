package owner

import (
	"testing"

	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
)

func TestJoinedIsExactlyTheOwnersRoot(t *testing.T) {
	o := composed(t)
	if !o.Joined(o.ID) || o.Joined(mutationcap.RootOf(&root{"root"})) || o.Joined(mutationcap.RootID{}) {
		t.Fatal("joined")
	}
	var absent *Capability
	if absent.Joined(o.ID) || absent.Joined(mutationcap.RootID{}) {
		t.Fatal("an absent owner is joined")
	}
}
