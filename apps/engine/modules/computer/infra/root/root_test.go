package root

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

// The workspace of a root is the one it holds when it is asked. A root without
// one, and a root that was given no native at all, are not a present workspace.
func TestWorkspaceIsTheNativeTheRootHolds(t *testing.T) {
	if (Root{}).Workspace() != nil {
		t.Fatal("a missing native passed for a dependency")
	}
	var native store.Files
	workspace := Root{Native: func() store.Files { return native }}.Workspace()
	if workspace() != nil {
		t.Fatal("an absent native passed for a workspace")
	}
	native = &struct{ store.Files }{}
	if workspace() != store.Workspace(native) {
		t.Fatal("another workspace")
	}
}
