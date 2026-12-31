package browse

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestReadyAsksTheRootForItsWorkspace(t *testing.T) {
	var native client.Folders
	c := New(Dependencies{Native: func() client.Folders { return native }})
	if c.Ready() || New(Dependencies{}).Ready() {
		t.Fatal("ready without a workspace")
	}
	native = disk{}
	if !c.Ready() {
		t.Fatal("the workspace of the call was not asked")
	}
}
