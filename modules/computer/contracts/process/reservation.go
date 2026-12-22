package process

import (
	"context"
	"time"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
)

// ReservationRequest is the exact intent one launch publishes before its
// effects, with the caller's own deadline.
type ReservationRequest struct {
	OperationID, OwnerID, SessionID, TaskID       string
	TaskEpoch                                     uint64
	ParticipantID, TurnID                         string
	Digest, WorkspaceID, Root, Cwd, Device, Inode string
	Write                                         bool
	Deadline                                      time.Time
}

type ReservationStatus string

const (
	Reserved ReservationStatus = "reserved"
	Existing ReservationStatus = "existing"
)

type ReservationResponse struct{ Status ReservationStatus }

// Publication publishes a launch intent atomically before its effects. An error
// or an absent reply is an unknown outcome.
type Publication interface {
	Reserve(context.Context, ReservationRequest) (*ReservationResponse, error)
}

// Reservation is the process service's launch reservation over one publication.
type Reservation struct{ publication Publication }

var _ processsvc.Reservation = (*Reservation)(nil)

// NewReservation holds the publication of one selected route.
func NewReservation(publication Publication) *Reservation {
	return &Reservation{publication: publication}
}

func (r *Reservation) Reserve(ctx context.Context, in processsvc.Intent) (*processsvc.ReservationReceipt, error) {
	if r == nil || r.publication == nil {
		return nil, failure(&processsvc.Failure{Code: "PROCESS_RESERVATION_UNKNOWN", Unknown: true})
	}
	b, s := in.Binding, in.Seal
	out, err := r.publication.Reserve(ctx, ReservationRequest{OperationID: in.OperationID,
		OwnerID: b.Identity.OwnerID, SessionID: b.Identity.SessionID, TaskID: b.Identity.TaskID, TaskEpoch: b.Identity.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID,
		Digest: s.Digest, WorkspaceID: s.WorkspaceID, Root: s.Root, Cwd: s.Cwd, Device: s.RootIdentity.Device, Inode: s.RootIdentity.Inode, Write: s.Write,
		Deadline: in.Deadline})
	if err != nil || out == nil {
		return nil, err
	}
	published := map[ReservationStatus]processsvc.ReservationStatus{Reserved: processsvc.Reserved, Existing: processsvc.Existing}
	// The receipt returns the caller's own intent, monotonic deadline included.
	return &processsvc.ReservationReceipt{Status: published[out.Status], Intent: in}, nil
}
