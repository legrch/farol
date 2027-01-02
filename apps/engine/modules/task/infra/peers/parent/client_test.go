package parent

import (
	"testing"

	"github.com/legrch/farol/pkg/envelope"
)

func TestPeerChecksTheRegistryAgainForEachGrant(t *testing.T) {
	registry := &fixtureRegistry{registryPeer, "owner"}
	peer := New(registryPeer, "owner", registry, envelope.ValidateValue, envelope.ValidID)
	if !peer.Bound() {
		t.Fatal("initial binding refused")
	}
	registry.peer.BackendGeneration = "successor"
	if peer.Bound() {
		t.Fatal("accepted a different generation")
	}
}
