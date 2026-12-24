package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Fixture is a test seam over one Service; production code never constructs
// it. Hold is used by the boot admission tests and by this package's harness.
// RecoveryDisposition, ReserveRecovery, CheckRecovery and SetClock serve the
// boot tests that interleave one recovery step with the real ledger or watch
// its clock reads.
// Renewal is the one approved residual (owner P10).
type Fixture[A any] struct{ s *Service[A] }

// FixtureOf returns the test seam of s.
func FixtureOf[A any](s *Service[A]) Fixture[A] { return Fixture[A]{s: s} }

// Hold takes the Service's one admission for a test that must prove an
// effect waits for it, and returns its release. A nil or ended context, or
// one that ends while waiting, is refused with the Service's refusal and
// takes nothing. A second release panics.
func (f Fixture[A]) Hold(ctx context.Context) (release func(), err error) {
	if err := f.s.enter(ctx); err != nil {
		return nil, err
	}
	released := false
	return func() {
		if released {
			panic("session: hold released twice")
		}
		released = true
		f.s.admission.Leave()
	}, nil
}

// Renewal is the current slot's renewal cancel and join, nil before it
// started. It reads without the admission.
//
// Residual, owner P10. Its only caller is
// TestNativeComputerRenewalSameSocketStoreSettingsAndRetainedMutation in
// tests/integration/computerroot, which stops the original slot's proactive
// poll before it models hours of renewal: newComputerConnector hardcodes
// systemclock.System{} as the session Timers, so that test cannot drive or
// stop the ticker any other way. Remove it when boot injects the session
// Timers.
func (f Fixture[A]) Renewal() (context.CancelFunc, <-chan struct{}) {
	if f.s.current == nil || f.s.current.renewalDone == nil {
		return nil, nil
	}
	return f.s.current.renewalCancel, f.s.current.renewalDone
}

// RecoveryDisposition classifies the recovery of one closed slot, as a Close
// and the stopped health answer do.
func (f Fixture[A]) RecoveryDisposition(ctx context.Context, origin client.ConnectorRecoveryOrigin) string {
	return f.s.recoveryDisposition(ctx, origin, false)
}

// ReserveRecovery is a recovery Open's reservation on its own.
func (f Fixture[A]) ReserveRecovery(ctx context.Context, origin client.ConnectorRecoveryOrigin) error {
	return f.s.reserveRecovery(ctx, origin)
}

// CheckRecovery is a recovery Open's recheck of its reservation on its own.
func (f Fixture[A]) CheckRecovery(ctx context.Context, origin client.ConnectorRecoveryOrigin) error {
	return f.s.recheckRecovery(ctx, origin)
}

// SetClock replaces the Service's clock. It takes no admission.
func (f Fixture[A]) SetClock(clock port.Clock) { f.s.clock = clock }
