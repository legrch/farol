package boot

import (
	"context"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	reservationct "github.com/legrch/farol/modules/task/contracts/reservation"
	processpeer "github.com/legrch/farol/modules/task/infra/peer/process"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
)

// taskProcessReservation maps immutable correlation between Computer's port and
// Task's peer of the selected route, which owns every publication decision.
type taskProcessReservation struct{ selected *processpeer.Reservation }

var _ processsvc.Reservation = (*taskProcessReservation)(nil)

func newTaskProcessReservation(route *taskrepo.Route) (*taskProcessReservation, error) {
	selected, err := processpeer.NewReservation(route)
	if err != nil {
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_RESERVATION_UNAVAILABLE")
	}
	return &taskProcessReservation{selected: selected}, nil
}

func (r *taskProcessReservation) Reserve(ctx context.Context, in processsvc.Intent) (*processsvc.ReservationReceipt, error) {
	if r == nil {
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_RESERVATION_UNKNOWN")
	}
	b, s := in.Binding, in.Seal
	status, err := r.selected.Reserve(ctx, reservationct.Intent{OperationID: in.OperationID,
		Binding: reservationct.Binding{OwnerID: b.Identity.OwnerID, SessionID: b.Identity.SessionID, TaskID: b.Identity.TaskID, TaskEpoch: b.Identity.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID},
		Seal:    reservationct.Seal{Digest: s.Digest, WorkspaceID: s.WorkspaceID, Root: s.Root, Cwd: s.Cwd, RootIdentity: reservationct.RootIdentity{Device: s.RootIdentity.Device, Inode: s.RootIdentity.Inode}, Write: s.Write},
	}, in.Deadline)
	if err != nil {
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_RESERVATION_UNKNOWN")
	}
	published := map[reservationct.Status]processsvc.ReservationStatus{reservationct.Reserved: processsvc.Reserved, reservationct.Existing: processsvc.Existing}
	// The receipt returns the caller's own intent, monotonic deadline included.
	return &processsvc.ReservationReceipt{Status: published[status], Intent: in}, nil
}
