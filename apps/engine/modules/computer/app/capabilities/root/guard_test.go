package root

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestGuardJoinsTheSlotPartsToTheirRoot(t *testing.T) {
	f := newFixture(t)
	c := New(f.dependencies())
	guarded := c.Guard(capabilityport.GuardParams{
		Host:        connector.Host{},
		Publication: identity.Publication{},
		Fence:       1,
	})
	parts, revocation := guarded.Attachment, guarded.Revocation
	if parts.Guard == nil || revocation != capabilityport.ConnectorRevocation(parts.Guard) || !parts.Guard.Joins(f.publications) {
		t.Fatal("guard of another root", parts)
	}
	if parts.Owner != nil || parts.Route != nil || parts.Built != nil || parts.Renewal != nil {
		t.Fatal("parts written before their port", parts)
	}
	// Each guard has a gate of its own, which its checks take.
	current := func(context.Context) {
		if err := parts.Guard.WithConnectorCurrent(context.Background(), capabilityport.WithConnectorCurrentParams{
			Host:    connector.Host{},
			Inspect: func(bool) error { return nil },
		}); err != nil {
			t.Fatal(err)
		}
	}
	current(context.Background())
	c.Guard(capabilityport.GuardParams{
		Host:        connector.Host{},
		Publication: identity.Publication{},
		Fence:       1,
	})
	if len(f.gates) != 2 || f.gates[0].locked != 1 || f.gates[1].locked != 0 {
		t.Fatal("gates", len(f.gates))
	}
}
