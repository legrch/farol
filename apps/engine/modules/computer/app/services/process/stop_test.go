package process

import (
	"context"
	"errors"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestCancelRequestUnknownIsStickyAndCleanupOutlivesDisclosureLease(t *testing.T) {
	s, c, e, _, p := setup(t)
	start(t, s)
	c.now = e.deadline
	e.revoked = true
	out, err := s.Stop(context.Background(), StopCommand{"owned-child"})
	if err != nil || out.Status != processdomain.CancelStatusRequested {
		t.Fatal(out, err)
	}
	out, err = s.Stop(context.Background(), StopCommand{"owned-child"})
	if err != nil || out.Status != processdomain.CancelStatusRequested || p.child.cancels != 1 {
		t.Fatal("cancel replay")
	}
	if out, err := s.Output(context.Background(), OutputCommand{Handle: "owned-child"}); err == nil || out != nil {
		t.Fatal("cleanup renewed output authority")
	}
}

func TestCancelRefusalStaysUnknownAndAlreadyTerminalDoesNotPublishCompletion(t *testing.T) {
	for _, mode := range []string{"refused", "already-terminal"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _, _, p := setup(t)
			start(t, s)
			if mode == "refused" {
				p.child.cancelError = errors.New("signal refused")
			} else {
				p.child.cancelStatus = processdomain.CancelStatusAlreadyTerminal
			}
			out, err := s.Stop(context.Background(), StopCommand{"owned-child"})
			if mode == "refused" {
				unknown(t, err)
			} else if err != nil || out.Status != processdomain.CancelStatusAlreadyTerminal || s.terminal || s.uncertain {
				t.Fatal("no-effect cancel ACK was lost or published terminal state")
			}
			s.Stop(context.Background(), StopCommand{"owned-child"})
			if p.child.cancels != 1 {
				t.Fatal("retried cancellation")
			}
		})
	}
}

func TestAlreadyTerminalCancelAllowsIndependentTerminalRead(t *testing.T) {
	s, _, _, _, p := setup(t)
	start(t, s)
	p.child.cancelStatus = processdomain.CancelStatusAlreadyTerminal
	ack, err := s.Stop(context.Background(), StopCommand{"owned-child"})
	if err != nil || ack.Status != processdomain.CancelStatusAlreadyTerminal || s.terminal {
		t.Fatal("cancel alone supplied terminal publication", ack, err)
	}
	code := 0
	p.child.observation = processdomain.Observation{Handle: "owned-child", Root: processdomain.RootExited, Waited: true, ExitCode: &code, GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupConfirmed, OutputDrained: true}
	out, err := s.Output(context.Background(), OutputCommand{Handle: "owned-child"})
	if err != nil || out.State != processdomain.Terminal || !s.terminal || s.uncertain {
		t.Fatal("independent terminal observation was poisoned by no-effect cancel", out, err)
	}
	if ack, err = s.Stop(context.Background(), StopCommand{"owned-child"}); err != nil || ack.Status != processdomain.CancelStatusAlreadyTerminal || p.child.cancels != 1 {
		t.Fatal("cached no-effect cancellation was repeated", ack, err)
	}
}
