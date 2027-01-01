package publication

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

func TestOwnersDeferTheMeasurementUntilStop(t *testing.T) {
	called := false
	owners := (Grants{HostID: "host"}).Owners(func() *source.Controls { called = true; return nil })
	if called || owners.Grants.HostID != "host" {
		t.Fatal(called, owners.Grants.HostID)
	}
	if _, _, ok := owners.Measured(); ok || !called {
		t.Fatal("missing measurement allowed a stop")
	}
}
