//go:build darwin || linux

// Package retirement is the end of one run of the core and what the next one is
// told of it: the retirement of a serve, the record of its exit and the
// admission of its successor, over real private stores. That the process ended,
// and how, is the test's own word.
package retirement_test

import (
	"context"
	"errors"
	"io"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/role"
)

// closed is a retired and closed first run, and the exit the desktop observed.
func closed(t *testing.T) (role.Launch, wire.CoreTerminalObservation) {
	t.Helper()
	role.Native(t)
	launch := role.First(t)
	return launch, role.Start(t, launch, role.Generation).Retire(t, "handoff-1")
}

func TestNativeRetirementRecorderReplyFailureFencesNextLifetime(t *testing.T) {
	for _, failure := range []string{"write", "late"} {
		t.Run(failure, func(t *testing.T) {
			launch, observed := closed(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := role.Record(ctx, launch, observed, func(wire.CoreRetirementAcknowledged) error {
				if failure == "late" {
					cancel()
					return nil
				}
				return io.ErrClosedPipe
			}); err == nil {
				t.Fatal("a lost reply was recorded as known")
			}
			// The desktop confirms the drain, which cannot erase a durable unknown.
			_ = role.Refused(t, role.Next(launch, "2"), "generation-2")
		})
	}
}

func TestNativeRetirementRequiresIndependentPreviousHostDrain(t *testing.T) {
	launch, observed := closed(t)
	if err := role.Record(context.Background(), launch, observed, role.Known); err != nil {
		t.Fatal(err)
	}
	next := role.Next(launch, "2")
	next.PreviousHostDrainConfirmed = false
	_ = role.Refused(t, next, "generation-2")
}

func TestNativeRetirementRefusesForcedTerminalAndMalformedDigest(t *testing.T) {
	for fault, change := range map[string]func(*wire.CoreTerminalObservation){
		"forced":  func(o *wire.CoreTerminalObservation) { o.Forced = true },
		"digest":  func(o *wire.CoreTerminalObservation) { o.AckDigest = "00" },
		"signal":  func(o *wire.CoreTerminalObservation) { o.Signal = "SIGTERM" },
		"nonzero": func(o *wire.CoreTerminalObservation) { o.ExitCode = "1" },
		"unknown": func(o *wire.CoreTerminalObservation) { o.ExitCode = "" },
	} {
		t.Run(fault, func(t *testing.T) {
			launch, observed := closed(t)
			change(&observed)
			calls := 0
			err := role.Record(context.Background(), launch, observed, func(wire.CoreRetirementAcknowledged) error { calls++; return errors.New("must not reply") })
			if err == nil || calls != 0 {
				t.Fatalf("an exit that is not clean was recorded: %v after %d replies", err, calls)
			}
		})
	}
}
