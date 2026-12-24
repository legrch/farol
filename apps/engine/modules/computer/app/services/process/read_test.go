package process

import (
	"testing"
)

func TestSupervisorObservationValidation(t *testing.T) {
	code := 0
	base := Observation{Handle: "child", Supervisor: SupervisorExited, Root: RootExited, Waited: true,
		ExitCode: &code, OutputDrained: true, GroupCleanup: CleanupUnverified, DescendantCleanup: CleanupUnverified}
	if !validObservation(&base, "child", Window{}) || base.Completed() != Exited {
		t.Fatal("valid supervised result rejected")
	}
	for _, change := range []func(*Observation){
		func(o *Observation) { o.Supervisor = "other" },
		func(o *Observation) { o.Root, o.Waited, o.ExitCode = RootRunning, false, nil },
		func(o *Observation) { o.OutputDrained = false },
		func(o *Observation) { o.Waited = false },
		func(o *Observation) { o.ExitSignal = 9 },
	} {
		bad := base
		change(&bad)
		if validObservation(&bad, "child", Window{}) {
			t.Fatal("contradictory supervisor facts accepted", bad)
		}
	}
}

// Between the end of a command and the end of its supervisor the cleanup is not
// proven, but it is not pending either.
func TestAnEndedCommandUnderItsSupervisor(t *testing.T) {
	code := 0
	out := Observation{Handle: "child", Supervisor: SupervisorRunning, Root: RootExited, Waited: true,
		ExitCode: &code, OutputDrained: true, GroupCleanup: CleanupUnverified, DescendantCleanup: CleanupUnverified}
	if !validObservation(&out, "child", Window{}) {
		t.Fatal("a known end rejected")
	}
	out.GroupCleanup, out.DescendantCleanup = CleanupPending, CleanupPending
	if validObservation(&out, "child", Window{}) {
		t.Fatal("an ended command with a cleanup pending accepted")
	}
}
