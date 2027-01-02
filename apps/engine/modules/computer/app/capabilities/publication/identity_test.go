package publication

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Identity is read from the root on each call and takes no gate, so a neighbor
// may ask it while the root's gates are held.
func TestIdentityReadsTheRootEachTimeWithoutAGate(t *testing.T) {
	h := newHarness(t)
	h.identity = authority.PublicationIdentity{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		ComputerID:        "computer",
	}
	h.fence.Lock()
	defer h.fence.Unlock()
	h.state.Lock()
	defer h.state.Unlock()
	for _, owner := range []string{"owner", "changed"} {
		h.identity.OwnerID = owner
		if out := h.svc.Identity(); out != h.identity {
			t.Fatal(out)
		}
	}
}

func TestAnAbsentRootHasNoIdentity(t *testing.T) {
	var absent *Capability
	if out := absent.Identity(); out != (authority.PublicationIdentity{}) {
		t.Fatal(out)
	}
}
