package delegation

import (
	"slices"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestPublishedEffectsNeedEveryHandoffRead(t *testing.T) {
	published := Published()
	if len(published) != 10 {
		t.Fatal("the published set changed", len(published))
	}
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.status", "task.handoff.result", "task.handoff.operation"}
	for name, required := range published {
		if !wire.KnownMethod(name) {
			t.Error("unknown method", name)
		}
		if effect := wire.RequiresOperationID(name); effect && !slices.Equal(required, reads) || !effect && required != nil {
			t.Error("another requirement", name, required)
		}
	}
	for _, read := range append(reads, "task.codex.selected.read") {
		if required, ok := published[read]; !ok || required != nil || wire.RequiresOperationID(read) {
			t.Error("a read is not published alone", read)
		}
	}
}

// The owner's list and stop of coding tasks are the desktop's alone: no
// connector may serve either.
func TestPublishedLeavesOutTheOwnersTaskMethods(t *testing.T) {
	published := Published()
	for _, owned := range []string{"task.owner.list", "task.owner.stop"} {
		if !wire.KnownMethod(owned) {
			t.Fatal("not a method", owned)
		}
		if _, ok := published[owned]; ok {
			t.Error("a connector may serve", owned)
		}
	}
}
