//go:build !darwin && !linux

package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func openDisk(context.Context, Roots) (storage, error) { return nil, fail(Unavailable, false) }

func withClosedInspection(context.Context, Roots, journal.Scope, func(ClosedInspection) error) error {
	return fail(Unavailable, false)
}

func acquireClosedInspection(context.Context, Roots, journal.Scope) (*ClosedLease, error) {
	return nil, fail(Unavailable, false)
}

func acquireInterruptedRetirementInspection(context.Context, Roots, journal.Scope) (*ClosedLease, error) {
	return nil, fail(Unavailable, false)
}

func acquireTerminatedRetirementInspection(context.Context, Roots, journal.Scope) (*ClosedLease, error) {
	return nil, fail(Unavailable, false)
}

func acquireAcknowledgedInspection(context.Context, Roots, handoff.Binding, string) (*AcknowledgedLease, error) {
	return nil, fail(Unavailable, false)
}

func acquirePreservationInspection(context.Context, Roots, journal.Scope) (*PreservationLease, error) {
	return nil, fail(Unavailable, false)
}
