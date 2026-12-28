package profile

import (
	"reflect"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

type fixtureRegistry struct {
	peer  wire.Context
	owner string
}

func (r *fixtureRegistry) Peer() wire.Context { return r.peer }
func (r *fixtureRegistry) Owner() string      { return r.owner }

var registryPeer = wire.Context{ProfileId: "profile", BackendGeneration: "backend"}

// joined judges as composition does.
func joined(peer wire.Context, owner string, chat Registry[wire.Context]) bool {
	return Bound(peer, owner, chat, Judges[wire.Context]{Peer: func(p wire.Context) error { return envelope.ValidateValue("Context", p) }, Owner: envelope.ValidID,
		Missing: func(v any) bool { return v == nil || reflect.ValueOf(v).IsNil() }})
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
