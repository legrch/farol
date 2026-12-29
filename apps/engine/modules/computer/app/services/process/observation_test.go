package process

import "testing"

// Facts that do not allow the state keep the refusal the caller always had.
func TestObservedRefusesFactsThatContradictTheState(t *testing.T) {
	code := 0
	running := Observation{Root: RootRunning, GroupCleanup: CleanupPending, DescendantCleanup: CleanupPending}
	waited := running
	waited.Waited = true
	ended := Observation{Supervisor: SupervisorExited, Root: RootExited, Waited: true, ExitCode: &code, OutputDrained: true,
		GroupCleanup: CleanupConfirmed, DescendantCleanup: CleanupUnverified}
	for name, out := range map[string]OutputResult{
		"waited while running":         {State: Running, Observation: waited},
		"terminal while running":       {State: Terminal, Observation: running},
		"running after the end":        {State: Running, Observation: ended},
		"terminal without the proof":   {State: Terminal, Observation: ended},
		"unknown over a contradiction": {State: Unknown, Observation: waited},
	} {
		result, err := observed(&out, nil)
		if f := failureOf(t, err); result != nil || f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
			t.Error(name, result, f)
		}
	}
	if _, err := observed(&OutputResult{State: Exited, Observation: ended}, nil); err != nil {
		t.Fatal(err)
	}
}
