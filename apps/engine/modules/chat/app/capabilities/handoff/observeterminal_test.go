package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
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

// The head stays Acknowledged until the host confirms the exact reply.
func TestTerminalStaysProvisionalUntilFinalized(t *testing.T) {
	ctx := context.Background()
	s, m, p, d := acknowledged(t)
	event := terminal(p, d)
	calls := 0
	err := s.ObserveTerminal(ctx, event, func(context.Context) error {
		calls++
		if m.calls != 3 || m.head.Record.Stage != handoff.Acknowledged || m.finalized != 0 || m.fenced {
			t.Fatal("terminal completed before confirmation")
		}
		if !m.guard.TryLock() {
			t.Fatal("host called under the store guard")
		}
		m.guard.Unlock()
		// The step keeps its own evidence even if the caller changes the input.
		*event.ExitCode = 7
		return nil
	})
	if err != nil || calls != 1 || m.abandoned != 0 || m.fenced {
		t.Fatal("confirmation did not complete exactly once", err, calls)
	}
	if m.head.Record.Stage != handoff.Terminated || *m.head.Record.Terminal.ExitCode != 0 || s.knownHead != m.head.Digest || m.finalized != 1 {
		t.Fatal("the finalized terminal was not published", m.head, m.finalized)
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
			err := s.ObserveTerminal(ctx, terminal(p, d), func(context.Context) error {
				t.Fatal("lost preparation requested confirmation")
				return nil
			})
			if err != domain.ErrHandoffUnknown || !m.fenced || m.head.Record.Stage != handoff.Acknowledged {
				t.Fatal("a lost preparation was not unknown and fenced", err)
			}
			if m.finalized != 0 || (fault != "prepare-nil" && m.abandoned != 1) {
				t.Fatal("lost preparation left open", m.finalized, m.abandoned)
			}
		})
	}
}

// cancellingGuard ends the call as soon as the store's work is prepared.
type cancellingGuard struct {
	owner.Gate
	cancel context.CancelFunc
}

func (g *cancellingGuard) Unlock() {
	g.Gate.Unlock()
	g.cancel()
}

func TestAbandonedTerminalIsNeverCompleted(t *testing.T) {
	lost := errors.New("lost reply")
	for _, end := range []string{"error", "early", "cancel", "panic", "missing"} {
		t.Run(end, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s, m, p, d := acknowledged(t)
			calls := 0
			confirm := func(context.Context) error {
				calls++
				switch end {
				case "cancel":
					cancel()
					return nil
				case "panic":
					panic(lost)
				}
				return lost
			}
			var want error = lost
			if end == "cancel" || end == "early" {
				want = context.Canceled
			}
			if end == "early" {
				s.guard = &cancellingGuard{
					Gate:   s.guard,
					cancel: cancel,
				}
			}
			if end == "missing" {
				confirm = nil
				want = domain.ErrHandoffInvalid
			}
			func() {
				if end == "panic" {
					defer func() {
						if recovered := recover(); recovered != lost {
							t.Fatalf("confirmation panic changed: %v", recovered)
						}
					}()
				}
				err := s.ObserveTerminal(ctx, terminal(p, d), confirm)
				if !errors.Is(err, domain.ErrHandoffUnknown) || !errors.Is(err, want) {
					t.Fatal("lost confirmation", err)
				}
			}()
			asked := 1
			if end == "missing" || end == "early" {
				asked = 0
			}
			if calls != asked {
				t.Fatal("confirmation count", calls)
			}
			if !m.fenced || m.abandoned != 1 || m.finalized != 0 || m.head.Record.Stage != handoff.Acknowledged {
				t.Fatal("abandoned terminal changed the head or stayed open", m.fenced, m.abandoned, m.finalized)
			}
			if err := observe(context.Background(), s, terminal(p, d)); err != domain.ErrHandoffUnknown || m.finalized != 0 {
				t.Fatal("an abandoned terminal was completed", err)
			}
			if _, err := consumeOnce(s, context.Background(), p, consumption()); err != domain.ErrHandoffUnknown {
				t.Fatal("an abandoned terminal did not leave the owner unknown", err)
			}
		})
	}
}

func TestLostTerminalCompletionIsNeverRetriedOrAbandoned(t *testing.T) {
	s, m, p, d := acknowledged(t)
	m.fault = "error"
	err := observe(context.Background(), s, terminal(p, d))
	if err != domain.ErrHandoffUnknown || !m.fenced || m.finalized != 1 || m.abandoned != 0 || m.head.Record.Stage != handoff.Terminated {
		t.Fatal("lost completion", err, m.finalized, m.abandoned)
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
			step, err := s.prepare(ctx, terminal(p, d))
			if err != nil {
				t.Fatal(err)
			}
			if when == "before" {
				cancel()
			} else {
				m.fault = "cancel"
			}
			if head, err := step.finalize(ctx); head != nil || err != domain.ErrHandoffUnknown || !m.fenced {
				t.Fatal("a cancelled completion was not unknown and fenced", err, m.fenced)
			}
		})
	}
}

func TestRecorderCompletesDespiteCancellationAfterConfirmation(t *testing.T) {
	_, m, p, d := acknowledged(t)
	recorder, err := (Recorders{}).Open(m)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
	m.fault = "cancel"
	err = recorder.ObserveTerminal(ctx, terminal(p, d), func(context.Context) error { return nil })
	if err != nil || ctx.Err() != context.Canceled || m.fenced || m.finalized != 1 || m.abandoned != 0 || m.head.Record.Stage != handoff.Terminated {
		t.Fatal("late cancellation interrupted the confirmed reply", err, m.fenced, m.finalized, m.abandoned)
	}
}
