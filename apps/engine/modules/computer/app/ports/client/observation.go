package client

import (
	"context"

	identity "github.com/legrch/farol/apps/engine/modules/computer/domain/observation"
)

// The held read-only identity observation dependency.

// HeldObservation retains its original directory-descriptor chain until Close.
// Snapshot returns a value copy, not a fresh authority or an open filesystem
// capability. The owner must Requalify at every future publication boundary.
// Failure or closing this instance never grants permission to retry an effect.
type HeldObservation interface {
	Snapshot() (identity.Observation, error)
	Requalify(context.Context) error
	Close() error
}

// ObservationHolder is a private, unwired prerequisite for a future owner-admitted
// continuity transition. It does not replace any live authority gate.
type ObservationHolder interface {
	Hold(context.Context, string) (HeldObservation, error)
}
