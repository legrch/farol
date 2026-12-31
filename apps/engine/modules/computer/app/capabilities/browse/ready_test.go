package browse

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

func TestReadyAsksTheRootForItsWorkspace(t *testing.T) {
	var native store.Folders
	c := New(Dependencies{Native: func() store.Folders { return native }})
	if c.Ready() || New(Dependencies{}).Ready() {
		t.Fatal("ready without a workspace")
	}
	native = disk{}
	if !c.Ready() {
		t.Fatal("the workspace of the call was not asked")
	}
}
