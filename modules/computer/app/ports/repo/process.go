package repo

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/process"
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

// ProcessReservation atomically publishes the exact intent before effects.
// Existing is observation only, including after restart. Nil/error/mismatched
// ACK is unknown. The root journal owner supplies this port; this module does
// not add a journal.
type ProcessReservation interface {
	Reserve(context.Context, process.Intent) (*ProcessReceipt, error)
}
