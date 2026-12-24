package process

import (
	"context"
	"errors"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"testing"
	"time"
)

// No codesign command is entered: every case is refused before the first spawn.
func TestVerifyExecutableSignaturesRefusesUnboundedInputsBeforeAnyCommand(t *testing.T) {
	future := time.Now().Add(time.Minute)
	for name, tc := range map[string]struct {
		ctx   context.Context
		until time.Time
		slot  string
	}{
		"nil context":   {nil, future, "/slot"},
		"no deadline":   {context.Background(), time.Time{}, "/slot"},
		"empty slot":    {context.Background(), future, ""},
		"relative slot": {context.Background(), future, "slot/App.app"},
	} {
		t.Run(name, func(t *testing.T) {
			err := VerifyExecutableSignatures(tc.ctx, tc.until, tc.slot)
			var failure *release.HelperRecoveryFailure
			if !errors.As(err, &failure) || failure.Code != "launch_signature_unknown" || !failure.Uncertain || !failure.Internal {
				t.Fatalf("got %v, want an uncertain internal launch_signature_unknown", err)
			}
		})
	}
}

func TestVerifyExecutableSignaturesRefusesAnExpiredOrCanceledAttempt(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		ctx   context.Context
		until time.Time
	}{
		"deadline passed": {context.Background(), time.Now().Add(-time.Second)},
		"context done":    {canceled, time.Now().Add(time.Minute)},
	} {
		t.Run(name, func(t *testing.T) {
			err := VerifyExecutableSignatures(tc.ctx, tc.until, "/slot/Farol.app")
			var failure *release.HelperRecoveryFailure
			if !errors.As(err, &failure) || failure.Code != "launch_signature_unknown" || !failure.Uncertain || failure.Internal {
				t.Fatalf("got %v, want an uncertain launch_signature_unknown", err)
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("the original deadline was not retained as the cause")
			}
		})
	}
}
