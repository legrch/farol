package resume

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Reservation is the authority reservation as a connector start takes it, as
// one of the resume's two holds. Neither hold refuses over a closed admission:
// the resume reads that under both.
type Reservation struct{ Owner capability.StartReservation }

var _ capability.ResumeHold = Reservation{}

// Held reports that somebody has the reservation.
func (r Reservation) Held() bool { return r.Owner.Held(context.Background()) }

// Hold takes it without waiting.
func (r Reservation) Hold() (func(), bool) { return r.Owner.HoldStart(context.Background()) }
