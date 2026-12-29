package process

import (
	"context"
	"errors"
	"testing"
)

func TestCancelRequestUnknownIsStickyAndCleanupOutlivesDisclosureLease(t *testing.T) {
	s, c, e, _, p := setup(t)
	start(t, s)
	c.now = e.deadline
	e.revoked = true
	out, err := s.Stop(context.Background(), StopCommand{"owned-child"})
	if err != nil || out.Status != CancelRequested {
		t.Fatal(out, err)
	}
	out, err = s.Stop(context.Background(), StopCommand{"owned-child"})
	if err != nil || out.Status != CancelRequested || p.child.cancels != 1 {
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
				p.child.cancelStatus = AlreadyTerminal
			}
			out, err := s.Stop(context.Background(), StopCommand{"owned-child"})
			if mode == "refused" {
				unknown(t, err)
			} else if err != nil || out.Status != AlreadyTerminal || s.terminal || s.uncertain {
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
	p.child.cancelStatus = AlreadyTerminal
	ack, err := s.Stop(context.Background(), StopCommand{"owned-child"})
	if err != nil || ack.Status != AlreadyTerminal || s.terminal {
		t.Fatal("cancel alone supplied terminal publication", ack, err)
	}
	code := 0
	p.child.observation = Observation{Handle: "owned-child", Root: RootExited, Waited: true, ExitCode: &code, GroupCleanup: CleanupConfirmed, DescendantCleanup: CleanupConfirmed, OutputDrained: true}
	out, err := s.Output(context.Background(), OutputCommand{Handle: "owned-child"})
	if err != nil || out.State != Terminal || !s.terminal || s.uncertain {
		t.Fatal("independent terminal observation was poisoned by no-effect cancel", out, err)
	}
	if ack, err = s.Stop(context.Background(), StopCommand{"owned-child"}); err != nil || ack.Status != AlreadyTerminal || p.child.cancels != 1 {
		t.Fatal("cached no-effect cancellation was repeated", ack, err)
	}
}
