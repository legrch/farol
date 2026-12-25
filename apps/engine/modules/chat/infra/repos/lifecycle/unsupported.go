//go:build !darwin && !linux

package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

type disk struct{}

func openDisk(context.Context, Root) (*disk, error)        { return nil, failure(Unavailable, false) }
func openRetiredDisk(context.Context, Root) (*disk, error) { return nil, failure(Unavailable, false) }
func (*disk) read(int) ([]byte, error)                     { return nil, failure(Unavailable, false) }
func (*disk) create(context.Context, []byte) error         { return failure(Unavailable, false) }
func (*disk) replace(context.Context, []byte, [32]byte, int) error {
	return failure(Unavailable, false)
}
func (*disk) close() error { return nil }

func withClosedInspection(context.Context, Root, journal.Scope, Limits, func(ClosedInspection) error) error {
	return failure(Unavailable, false)
}

func acquireClosedInspection(context.Context, Root, journal.Scope, Limits) (*ClosedLease, error) {
	return nil, failure(Unavailable, false)
}

func acquireInterruptedRetirementInspection(context.Context, Root, journal.Scope, Limits) (*ClosedLease, error) {
	return nil, failure(Unavailable, false)
}

func inspectClosedSnapshot(context.Context, Root, Limits) (*Inspection, error) {
	return nil, failure(Unavailable, false)
}

func acquirePreservationInspection(context.Context, Root, journal.Scope, Limits) (*PreservationLease, error) {
	return nil, failure(Unavailable, false)
}
