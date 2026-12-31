package process

import (
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Facts that do not allow the state keep the refusal the caller always had.
func TestObservedRefusesFactsThatContradictTheState(t *testing.T) {
	code := 0
	running := processdomain.Observation{Root: processdomain.RootRunning, GroupCleanup: processdomain.CleanupPending, DescendantCleanup: processdomain.CleanupPending}
	waited := running
	waited.Waited = true
	ended := processdomain.Observation{Supervisor: processdomain.SupervisorExited, Root: processdomain.RootExited, Waited: true, ExitCode: &code, OutputDrained: true,
		GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupUnverified}
	for name, out := range map[string]processdomain.Reading{
		"waited while running":         {State: processdomain.Running, Observation: waited},
		"terminal while running":       {State: processdomain.Terminal, Observation: running},
		"running after the end":        {State: processdomain.Running, Observation: ended},
		"terminal without the proof":   {State: processdomain.Terminal, Observation: ended},
		"unknown over a contradiction": {State: processdomain.Unknown, Observation: waited},
	} {
		result, err := observed(&out, nil)
		if f := failureOf(t, err); result != nil || f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
			t.Error(name, result, f)
		}
	}
	if _, err := observed(&processdomain.Reading{State: processdomain.Exited, Observation: ended}, nil); err != nil {
		t.Fatal(err)
	}
}
