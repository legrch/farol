package process

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestCancelRequestUnknownIsStickyAndCleanupOutlivesDisclosureLease(t *testing.T) {
	s, c, e, _, p := setup(t)
	start(t, s)
	c.now = e.deadline
	e.revoked = true
	out, err := s.Stop(context.Background(), "owned-child")
	if err != nil || out != process.CancelStatusRequested {
		t.Fatal(out, err)
	}
	out, err = s.Stop(context.Background(), "owned-child")
	if err != nil || out != process.CancelStatusRequested || p.child.cancels != 1 {
		t.Fatal("cancel replay")
	}
	if out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"}); err == nil || out != nil {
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
				p.child.cancelStatus = process.CancelStatusAlreadyTerminal
			}
			out, err := s.Stop(context.Background(), "owned-child")
			if mode == "refused" {
				unknown(t, err)
			} else if err != nil || out != process.CancelStatusAlreadyTerminal || s.terminal || s.uncertain {
				t.Fatal("no-effect cancel ACK was lost or published terminal state")
			}
			s.Stop(context.Background(), "owned-child")
			if p.child.cancels != 1 {
				t.Fatal("retried cancellation")
			}
		})
	}
}

func TestAlreadyTerminalCancelAllowsIndependentTerminalRead(t *testing.T) {
	s, _, _, _, p := setup(t)
	start(t, s)
	p.child.cancelStatus = process.CancelStatusAlreadyTerminal
	ack, err := s.Stop(context.Background(), "owned-child")
	if err != nil || ack != process.CancelStatusAlreadyTerminal || s.terminal {
		t.Fatal("cancel alone supplied terminal publication", ack, err)
	}
	code := 0
	p.child.observation = process.Observation{
		Handle:            "owned-child",
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &code,
		GroupCleanup:      process.CleanupConfirmed,
		DescendantCleanup: process.CleanupConfirmed,
		OutputDrained:     true,
	}
	out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"})
	if err != nil || out.State != process.Terminal || !s.terminal || s.uncertain {
		t.Fatal("independent terminal observation was poisoned by no-effect cancel", out, err)
	}
	if ack, err = s.Stop(context.Background(), "owned-child"); err != nil || ack != process.CancelStatusAlreadyTerminal || p.child.cancels != 1 {
		t.Fatal("cached no-effect cancellation was repeated", ack, err)
	}
}
