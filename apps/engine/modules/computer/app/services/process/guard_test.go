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
