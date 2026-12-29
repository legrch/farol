package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestTerminalRejectsUnknownSignalForcedAndBeforeKnownACK(t *testing.T) {
	for _, name := range []string{"signal", "exit1", "no-code", "kind", "stop-missing", "forced", "no-ACK", "crossed-ACK"} {
		t.Run(name, func(t *testing.T) {
			s, m, p, d := acknowledged(t)
			event := terminal(p, d)
			switch name {
			case "signal":
				event.Signal = "SIGTERM"
			case "exit1":
				n := 1
				event.ExitCode = &n
			case "no-code":
				event.ExitCode = nil
			case "kind":
				event.Kind = "EOF"
			case "stop-missing":
				event.StopMode = ""
			case "forced":
				event.StopMode = handoff.ForcedStop
			case "no-ACK":
				event.KnownACKDigest = [32]byte{}
			case "crossed-ACK":
				event.KnownACKDigest[0]++
			}
			if err := observe(context.Background(), s, event); err == nil || m.calls != 2 {
				t.Fatal("unclean terminal admitted", err)
			}
		})
	}
}

// ObserveTerminal publishes nothing by itself: the head stays Acknowledged
// until the caller finalizes. A lost or cancelled preparation is unknown and
// fences; a finalized step is consumable.
func TestTerminalStaysProvisionalUntilFinalized(t *testing.T) {
	ctx := context.Background()
	s, m, p, d := acknowledged(t)
	event := terminal(p, d)
	step, err := observed(s, ctx, event)
	if err != nil || step == nil || m.head.Record.Stage != handoff.Acknowledged || m.finalized != 0 || m.fenced {
		t.Fatal("the terminal was completed by its observation", err)
	}
	// The step keeps its own evidence: the caller's changes no more.
	*event.ExitCode = 7
	head, err := step.Finalize(ctx)
	if err != nil || head.Record.Stage != handoff.Terminated || *head.Record.Terminal.ExitCode != 0 || head.Digest != m.head.Digest || m.finalized != 1 {
		t.Fatal("the finalized terminal was not published", err)
	}
	if _, err := consumeOnce(s, ctx, p, consumption()); err != nil {
		t.Fatal(err)
	}
	for _, fault := range []string{"prepare-error", "prepare-nil", "prepare-cancel"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
			s, m, p, d := acknowledged(t)
			m.fault = fault
			step, err := observed(s, ctx, terminal(p, d))
			if step != nil || err != Unknown || !m.fenced || m.head.Record.Stage != handoff.Acknowledged {
				t.Fatal("a lost preparation was not unknown and fenced", err)
			}
		})
	}
}

// Abandoning fences the store and leaves the owner unknown; nothing completes
// the step afterwards.
func TestAbandonedTerminalIsNeverCompleted(t *testing.T) {
	ctx := context.Background()
	s, m, p, d := acknowledged(t)
	step, err := observed(s, ctx, terminal(p, d))
	if err != nil {
		t.Fatal(err)
	}
	if err := step.Abandon(ctx); err != nil || !m.fenced {
		t.Fatal("abandonment did not reach the store", err)
	}
	if head, err := step.Finalize(ctx); head != nil || err != Unknown || m.finalized != 0 {
		t.Fatal("an abandoned terminal was completed", err)
	}
	if _, err := consumeOnce(s, ctx, p, consumption()); err != Unknown {
		t.Fatal("an abandoned terminal did not leave the owner unknown", err)
	}
}

// A completion whose context ends, before or during the store's work, is
// UNKNOWN and fences, never a cancellation the caller could read as no effect.
func TestCancelledTerminalCompletionIsUnknown(t *testing.T) {
	for _, when := range []string{"before", "during"} {
		t.Run(when, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
			s, m, p, d := acknowledged(t)
			step, err := observed(s, ctx, terminal(p, d))
			if err != nil {
				t.Fatal(err)
			}
			if when == "before" {
				cancel()
			} else {
				m.fault = "cancel"
			}
			if head, err := step.Finalize(ctx); head != nil || err != Unknown || !m.fenced {
				t.Fatal("a cancelled completion was not unknown and fenced", err, m.fenced)
			}
		})
	}
}
