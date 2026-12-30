package process

import (
	"context"
	"testing"
	"time"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Controlled original-child observations, not native supervisor qualification.
func TestSupervisedResultPreservesRootFactsWithoutCleanupPromotion(t *testing.T) {
	f := newOwnedFixture(t, []byte("output"), []byte("diagnostic"), true)
	supervisor := processdomain.SupervisorRunning
	f.child.mutate = func(_ int, o *Observation) {
		o.Supervisor = supervisor
		o.GroupCleanup, o.DescendantCleanup = processdomain.CleanupUnverified, processdomain.CleanupUnverified
	}
	read, err := f.s.Output(context.Background(), OutputCommand{Handle: f.child.handle})
	if err != nil || read.State != processdomain.Running || f.s.uncertain || f.s.terminal || read.Observation.Root != processdomain.RootExited || read.Observation.ExitCode == nil {
		t.Fatal("pending supervisor either claimed completion or poisoned original observation", read, err)
	}
	supervisor = processdomain.SupervisorExited
	completeOwned(t, f)
	// Internal retention requires neither renewal nor current READ disclosure.
	f.clock.now = f.clock.now.Add(time.Minute)
	f.lease.closed = true
	result, err := f.s.capture(context.Background())
	if err != nil || result.State() != processdomain.Exited || string(result.Observation.Stdout) != "output" ||
		result.Observation.Supervisor != processdomain.SupervisorExited || result.Observation.GroupCleanup != processdomain.CleanupUnverified ||
		result.Observation.DescendantCleanup != processdomain.CleanupUnverified || !f.s.terminal {
		t.Fatal("known root result lost or cleanup promoted", result, err)
	}
	if f.child.waits.Load() != 1 || f.launch.calls != 1 || f.r.calls != 1 || f.child.cancels != 0 {
		t.Fatal("retention changed original execution")
	}
	if out, err := f.s.Output(context.Background(), OutputCommand{Handle: f.child.handle}); out != nil || err == nil {
		t.Fatal("retention renewed disclosure")
	}
}

func TestSupervisedResultDoesNotClearUnknownOrIncompleteOwnership(t *testing.T) {
	for _, name := range []string{"legacy", "running", "unknown", "undrained", "running-root", "pending-cleanup", "prior-unknown", "cancel-unknown"} {
		t.Run(name, func(t *testing.T) {
			f := newOwnedFixture(t, []byte("output"), nil, true)
			f.child.mutate = func(_ int, o *Observation) {
				o.Supervisor = processdomain.SupervisorExited
				o.GroupCleanup, o.DescendantCleanup = processdomain.CleanupUnverified, processdomain.CleanupUnverified
				switch name {
				case "legacy":
					o.Supervisor = ""
				case "running":
					o.Supervisor = processdomain.SupervisorRunning
				case "unknown":
					o.Supervisor = processdomain.SupervisorUnknown
				case "undrained":
					o.OutputDrained = false
				case "running-root":
					o.Root, o.Waited, o.ExitCode = processdomain.RootRunning, false, nil
				case "pending-cleanup":
					o.GroupCleanup = processdomain.CleanupPending
				}
			}
			if name == "prior-unknown" {
				f.s.uncertain = true
				if err := waitOwned(t, context.Background(), f.s); err == nil {
					t.Fatal("unknown operation regained completion ownership")
				}
			} else {
				completeOwned(t, f)
			}
			if name == "cancel-unknown" {
				f.s.cancelAttempted = true
				f.s.cancelFailure = fail("PROCESS_CANCEL_UNKNOWN", true)
			}
			refuseOwned(t, f.s)
			if f.s.terminal || f.launch.calls != 1 || f.r.calls != 1 {
				t.Fatal("unverified execution became settled or was reissued")
			}
		})
	}
}
