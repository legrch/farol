package root

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

func TestGuardJoinsTheSlotPartsToTheirRoot(t *testing.T) {
	f := newFixture(t)
	c := New(f.dependencies())
	parts, revocation := c.Guard(connector.Host{}, connectorwire.Publication{}, 1)
	if parts.Guard == nil || revocation != capability.ConnectorRevocation(parts.Guard) || !parts.Guard.Joins(f.publications) {
		t.Fatal("guard of another root", parts)
	}
	if parts.Owner != nil || parts.Route != nil || parts.Built != nil || parts.Renewal != nil {
		t.Fatal("parts written before their port", parts)
	}
	// Each guard has a gate of its own, which its checks take.
	current := func(context.Context) {
		if err := parts.Guard.WithConnectorCurrent(context.Background(), connector.Host{}, func(bool) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	current(context.Background())
	c.Guard(connector.Host{}, connectorwire.Publication{}, 1)
	if len(f.gates) != 2 || f.gates[0].locked != 1 || f.gates[1].locked != 0 {
		t.Fatal("gates", len(f.gates))
	}
}
