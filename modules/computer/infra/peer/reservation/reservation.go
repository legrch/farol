// Package reservation answers the Computer process owner's launch publication
// from Task's published reservation of the selected route, which owns every
// publication decision. It never creates a journal, extends a deadline or turns
// retained state into permission.
package reservation

import (
	"context"
	"time"

	processct "github.com/legrch/farol/modules/computer/contracts/process"
	reservationct "github.com/legrch/farol/modules/task/contracts/reservation"
)

const (
	unavailable = "TASK_RUNTIME_RESERVATION_UNAVAILABLE"
	unknown     = "TASK_RUNTIME_RESERVATION_UNKNOWN"
)

// Reservation maps immutable correlation between Computer's publication and the
// reservation of one selected Task route.
type Reservation struct {
	selected *reservationct.Contract
	refuse   func(string) error
}

var _ processct.Publication = (*Reservation)(nil)

// New maps onto the reservation Task opened for the selected route; one it could
// not open is unavailable. refuse builds the public refusal composition reports.
func New(selected *reservationct.Contract, opened error, refuse func(string) error) (*Reservation, error) {
	if opened != nil || selected == nil {
		return nil, refuse(unavailable)
	}
	return &Reservation{selected: selected, refuse: refuse}, nil
}

// Reserve keeps Reserved, Existing and unknown distinct. The journal must echo
// the whole intent carrying the caller's original deadline; every failure may
// follow publication, so it is unknown.
func (r *Reservation) Reserve(ctx context.Context, in processct.ReservationRequest) (*processct.ReservationResponse, error) {
	if r == nil || r.selected == nil {
		return nil, &reservationct.Failure{Code: unknown}
	}
	if ctx == nil || ctx.Err() != nil {
		return nil, r.refuse(unknown)
	}
	// UnixNano overflows outside its representable interval. Require the original
	// positive instant to round-trip.
	nanos := in.Deadline.UnixNano()
	if nanos <= 0 || !time.Unix(0, nanos).Equal(in.Deadline) {
		return nil, r.refuse(unknown)
	}
	intent := reservationct.Intent{OperationID: in.OperationID,
		Binding:          reservationct.Binding{OwnerID: in.OwnerID, SessionID: in.SessionID, TaskID: in.TaskID, TaskEpoch: in.TaskEpoch, ParticipantID: in.ParticipantID, TurnID: in.TurnID},
		Seal:             reservationct.Seal{Digest: in.Digest, WorkspaceID: in.WorkspaceID, Root: in.Root, Cwd: in.Cwd, RootIdentity: reservationct.RootIdentity{Device: in.Device, Inode: in.Inode}, Write: in.Write},
		DeadlineUnixNano: nanos}
	out, err := r.selected.Reserve(ctx, intent)
	if err != nil || out == nil || out.Intent != intent || ctx.Err() != nil {
		return nil, r.refuse(unknown)
	}
	switch out.Status {
	case reservationct.Reserved:
		return &processct.ReservationResponse{Status: processct.Reserved}, nil
	case reservationct.Existing:
		return &processct.ReservationResponse{Status: processct.Existing}, nil
	}
	return nil, r.refuse(unknown)
}
