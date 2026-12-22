package process

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/task/app/port"
	reservationct "github.com/legrch/farol/modules/task/contracts/reservation"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Reservation answers the Computer process owner's launch publication from the
// selected Task route, which owns the journal and admission. It never creates a
// journal, extends a deadline or turns retained state into permission.
type Reservation struct{ selected *reservationct.Contract }

func NewReservation(owner port.SelectedReservation) (*Reservation, error) {
	selected, err := reservationct.New(owner)
	if err != nil {
		return nil, err
	}
	return &Reservation{selected: selected}, nil
}

// Reserve keeps Reserved, Existing and unknown distinct. The journal must echo
// the whole intent carrying the caller's original deadline; every failure may
// follow publication, so it is unknown.
func (r *Reservation) Reserve(ctx context.Context, intent reservationct.Intent, deadline time.Time) (reservationct.Status, error) {
	if r == nil || r.selected == nil || ctx == nil || ctx.Err() != nil {
		return "", task.ErrUnknown
	}
	// UnixNano overflows outside its representable interval. Require the original
	// positive instant to round-trip.
	nanos := deadline.UnixNano()
	if nanos <= 0 || !time.Unix(0, nanos).Equal(deadline) {
		return "", task.ErrUnknown
	}
	intent.DeadlineUnixNano = nanos
	out, err := r.selected.Reserve(ctx, intent)
	if err != nil || out == nil || out.Intent != intent || ctx.Err() != nil {
		return "", task.ErrUnknown
	}
	switch out.Status {
	case reservationct.Reserved, reservationct.Existing:
		return out.Status, nil
	}
	return "", task.ErrUnknown
}
