package browse

import (
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestReadyAsksTheRootForItsWorkspace(t *testing.T) {
	var native clientport.Folders
	c := New(Deps{Native: nativeFoldersStub(func() clientport.Folders { return native })})
	if c.Ready() || New(Deps{}).Ready() {
		t.Fatal("ready without a workspace")
	}
	native = disk{}
	if !c.Ready() {
		t.Fatal("the workspace of the call was not asked")
	}
}
