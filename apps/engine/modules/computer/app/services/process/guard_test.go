package process

import (
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestObservedMapsAnEmptyReadAsUnknown(t *testing.T) {
	if _, err := observed(nil, nil); failureOf(t, err).Code != "PROCESS_OBSERVATION_UNKNOWN" {
		t.Fatal("empty read")
	}
	out, err := observed(&processdomain.Reading{State: processdomain.Running, Observation: processdomain.Observation{Root: processdomain.RootRunning, GroupCleanup: processdomain.CleanupPending, DescendantCleanup: processdomain.CleanupPending}}, nil)
	if err != nil || out.Response.State != processdomain.Running {
		t.Fatal("read result lost")
	}
}

func TestGuardIsTheLiveReadAuthority(t *testing.T) {
	h := newConnectorHarness(t)
	lease := &readLease{}
	g := h.c.guard(lease, "operation", nil)
	if g.readLease != lease || g.c != h.c || g.operation != "operation" || g.original != nil {
		t.Fatal("guard changed the admitted selection")
	}
}
