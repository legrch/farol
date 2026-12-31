package process

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestSupervisorObservationValidation(t *testing.T) {
	code := 0
	base := processdomain.Observation{Handle: "child", Supervisor: processdomain.SupervisorExited, Root: processdomain.RootExited, Waited: true,
		ExitCode: &code, OutputDrained: true, GroupCleanup: processdomain.CleanupUnverified, DescendantCleanup: processdomain.CleanupUnverified}
	if !validObservation(&base, "child", client.Window{}) || base.Completed() != processdomain.Exited {
		t.Fatal("valid supervised result rejected")
	}
	for _, change := range []func(*processdomain.Observation){
		func(o *processdomain.Observation) { o.Supervisor = "other" },
		func(o *processdomain.Observation) {
			o.Root, o.Waited, o.ExitCode = processdomain.RootRunning, false, nil
		},
		func(o *processdomain.Observation) { o.OutputDrained = false },
		func(o *processdomain.Observation) { o.Waited = false },
		func(o *processdomain.Observation) { o.ExitSignal = 9 },
	} {
		bad := base
		change(&bad)
		if validObservation(&bad, "child", client.Window{}) {
			t.Fatal("contradictory supervisor facts accepted", bad)
		}
	}
}

// Between the end of a command and the end of its supervisor the cleanup is not
// proven, but it is not pending either.
func TestAnEndedCommandUnderItsSupervisor(t *testing.T) {
	code := 0
	out := processdomain.Observation{Handle: "child", Supervisor: processdomain.SupervisorRunning, Root: processdomain.RootExited, Waited: true,
		ExitCode: &code, OutputDrained: true, GroupCleanup: processdomain.CleanupUnverified, DescendantCleanup: processdomain.CleanupUnverified}
	if !validObservation(&out, "child", client.Window{}) {
		t.Fatal("a known end rejected")
	}
	out.GroupCleanup, out.DescendantCleanup = processdomain.CleanupPending, processdomain.CleanupPending
	if validObservation(&out, "child", client.Window{}) {
		t.Fatal("an ended command with a cleanup pending accepted")
	}
}

func TestFinalDisclosureRevocationAndMalformedOffsets(t *testing.T) {
	s, _, e, _, p := setup(t)
	start(t, s)
	p.child.observation.Stdout = []byte("abc")
	p.child.observation.StdoutBytes = 3
	p.child.observation.StdoutNext = 3
	p.child.afterRead = func() { e.revoked = true }
	out, err := s.Output(context.Background(), OutputCommand{Handle: "owned-child"})
	if err == nil || out != nil {
		t.Fatal("disclosed after revoke")
	}
	e.revoked = false
	p.child.afterRead = nil
	p.child.observation.StdoutNext = 4
	out, err = s.Output(context.Background(), OutputCommand{Handle: "owned-child"})
	if out != nil {
		t.Fatal("malformed bytes disclosed")
	}
	unknown(t, err)
}

func TestOwningHandleCannotDriftOrSelectReplacement(t *testing.T) {
	s, _, _, _, p := setup(t)
	start(t, s)
	p.child.handle = "replacement"
	if out, err := s.Output(context.Background(), OutputCommand{Handle: "owned-child"}); out != nil || err == nil || p.child.reads != 0 {
		t.Fatal("drifting producer was read")
	}
	if out, err := s.Stop(context.Background(), StopCommand{Handle: "replacement"}); out != nil || err == nil || p.child.cancels != 0 {
		t.Fatal("body selected replacement")
	}
	if out, err := s.Dispatch(context.Background(), DispatchCommand{"operation"}); out != nil || err == nil || p.calls != 1 {
		t.Fatal("start reselected owning handle")
	}
	p.child.handle = "owned-child"
	if out, err := s.Dispatch(context.Background(), DispatchCommand{"operation"}); out != nil || err == nil {
		t.Fatal("handle drift unknown was cleared")
	}
}
