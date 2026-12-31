package publication

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

func TestOwnersDeferTheMeasurementUntilStop(t *testing.T) {
	called := false
	owners := (Grants{HostID: "host"}).Owners(func() *sourcect.Controls { called = true; return nil })
	if called || owners.Grants.HostID != "host" {
		t.Fatal(called, owners.Grants.HostID)
	}
	if _, _, ok := owners.Measured(); ok || !called {
		t.Fatal("missing measurement allowed a stop")
	}
}

func TestHandoffGrantsAreLocalToTheirLaunch(t *testing.T) {
	first := (Publication{}).Handoff("host", task.HandoffRights{See: true, Create: true}, nil, nil, nil)
	second := (Publication{}).Handoff("", task.HandoffRights{}, nil, nil, nil)
	if !first.See || !first.Create || first.Control || first.HostID != "host" || second.See || second.Create || second.Control || first.Retained == nil || first.Retained == second.Retained {
		t.Fatal(first, second)
	}
}
