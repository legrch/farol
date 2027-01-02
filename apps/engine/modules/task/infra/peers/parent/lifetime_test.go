package parent

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

type backend struct {
	Backend
}

func (backend) Peer() wire.Context {
	return wire.Context{
		ProfileId:         "abc",
		BackendGeneration: "8",
	}
}
func (backend) Owner() string { return "desktop" }

func TestOriginNamesTheCurrentBackend(t *testing.T) {
	if got := Origin(backend{}); got.ProfileID != "abc" || got.BackendGeneration != "8" || got.OwnerID != "desktop" {
		t.Fatal(got)
	}
}

type fixtureRegistry struct {
	peer  wire.Context
	owner string
}

func (r *fixtureRegistry) Peer() wire.Context { return r.peer }

func (r *fixtureRegistry) Owner() string { return r.owner }

var registryPeer = wire.Context{
	ProfileId:         "profile",
	BackendGeneration: "backend",
}

// joined judges as composition does.
func joined(peer wire.Context, owner string, chat Backend) bool {
	return Bound(peer, owner, chat, envelope.ValidateValue, envelope.ValidID)
}

func TestBoundNeedsOnePeerOwnerAndRegistry(t *testing.T) {
	registry := &fixtureRegistry{registryPeer, "owner"}
	if !joined(registryPeer, "owner", registry) {
		t.Fatal("one backend refused")
	}
	var typed *fixtureRegistry
	other := registryPeer
	other.BackendGeneration = "restarted"
	for name, got := range map[string]bool{
		"context": joined(wire.Context{}, "owner", &fixtureRegistry{wire.Context{}, "owner"}),
		"owner":   joined(registryPeer, "", &fixtureRegistry{registryPeer, ""}),
		"absent":  joined(registryPeer, "owner", nil),
		"typed":   joined(registryPeer, "owner", typed),
		"peer":    joined(other, "owner", registry),
		"other":   joined(registryPeer, "another", registry),
	} {
		if got {
			t.Fatal("unjoined identity accepted", name)
		}
	}
}
