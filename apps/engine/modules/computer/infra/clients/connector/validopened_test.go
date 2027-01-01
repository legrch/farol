package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestValidOpenedChecksTheWireShape(t *testing.T) {
	codec := Codec{}
	opened := codecOpened()
	if !codec.ValidOpened(opened) {
		t.Fatal("a valid shape was refused")
	}
	for _, level := range []authority.Commands{authority.NoCommands, authority.VerificationCommands, authority.WorkspaceCommands, authority.FullCommands} {
		opened.Commands = level
		if !codec.ValidOpened(opened) {
			t.Fatalf("a connection with commands %q was refused", level)
		}
	}
	if codec.ValidOpened(connector.Opened{}) {
		t.Fatal("an empty shape passed the schema")
	}
}
