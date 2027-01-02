package owner

import (
	"testing"

	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
)

func TestEditWriterIsJoinedToItsOwnRootAlone(t *testing.T) {
	o := composed(t)
	writer := o.EditWriter(o.ID)
	if writer.Records == nil || !writer.Joined || writer.Engine == nil || writer.Digester != o.Writes.Digester {
		t.Fatal("own root", writer)
	}
	if o.EditWriter(mutationcap.RootOf(&root{"root"})).Joined {
		t.Fatal("another root was joined")
	}
	var absent *Capability
	if got := absent.EditWriter(o.ID); got != (writecap.Writer{}) {
		t.Fatal("an absent owner writes", got)
	}
}
