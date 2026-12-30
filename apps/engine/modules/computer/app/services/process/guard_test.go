package process

import "testing"

func TestObservedMapsAnEmptyReadAsUnknown(t *testing.T) {
	if _, err := observed(nil, nil); failureOf(t, err).Code != "PROCESS_OBSERVATION_UNKNOWN" {
		t.Fatal("empty read")
	}
	out, err := observed(&OutputResult{State: Running, Observation: Observation{Root: RootRunning, GroupCleanup: CleanupPending, DescendantCleanup: CleanupPending}}, nil)
	if err != nil || out.Response.State != Running {
		t.Fatal("read result lost")
	}
}

func TestGuardIsTheLiveReadAuthority(t *testing.T) {
	h := newConnectorHarness(t)
	lease := &ReadLease{}
	g := h.c.guard(lease, "operation", nil)
	if g.ReadLease != lease || g.c != h.c || g.operation != "operation" || g.original != nil {
		t.Fatal("guard changed the admitted selection")
	}
}
