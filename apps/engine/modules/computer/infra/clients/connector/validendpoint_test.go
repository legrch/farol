package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestValidEndpointChecksTheWireShape(t *testing.T) {
	codec := Codec{}
	if !codec.ValidEndpoint(codecOpened().Endpoint) || codec.ValidEndpoint(connector.Endpoint{}) {
		t.Fatal("unexpected endpoint validation")
	}
}
