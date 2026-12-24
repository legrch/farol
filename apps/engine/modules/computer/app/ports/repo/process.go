package repo

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type ReservationStatus string

const (
	Reserved ReservationStatus = "reserved"
	Existing ReservationStatus = "existing"
)

type ProcessReceipt struct {
	Status ReservationStatus
	Intent process.Intent
}

// ErrOperationRecorded is in the chain of a refused Reserve when the journal
// held a record of the operation before this call, which therefore wrote
// nothing.
var ErrOperationRecorded = errors.New("process operation already recorded")

// ProcessReservation atomically publishes the exact intent before effects.
// Existing is observation only, including after restart. Nil/error/mismatched
// ACK is unknown. The root journal owner supplies this port; this module does
// not add a journal.
type ProcessReservation interface {
	Reserve(context.Context, process.Intent) (*ProcessReceipt, error)
}
