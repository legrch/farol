//go:build !darwin && !linux

package handoff

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/port"
)

func openDisk(context.Context, Roots) (storage, error) { return nil, fail(Unavailable, false) }

func withClosedInspection(context.Context, Roots, port.JournalScope, func(ClosedInspection) error) error {
	return fail(Unavailable, false)
}

func acquireClosedInspection(context.Context, Roots, port.JournalScope) (*ClosedLease, error) {
	return nil, fail(Unavailable, false)
}

func acquireInterruptedRetirementInspection(context.Context, Roots, port.JournalScope) (*ClosedLease, error) {
	return nil, fail(Unavailable, false)
}

func acquireTerminatedRetirementInspection(context.Context, Roots, port.JournalScope) (*ClosedLease, error) {
	return nil, fail(Unavailable, false)
}

func acquireAcknowledgedInspection(context.Context, Roots, port.HandoffBinding, string) (*AcknowledgedLease, error) {
	return nil, fail(Unavailable, false)
}

func acquirePreservationInspection(context.Context, Roots, port.JournalScope) (*PreservationLease, error) {
	return nil, fail(Unavailable, false)
}
