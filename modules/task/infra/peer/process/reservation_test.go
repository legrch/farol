package process

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/task/app/port"
	reservationct "github.com/legrch/farol/modules/task/contracts/reservation"
	"github.com/legrch/farol/modules/task/domain/task"
)

type reservationRoute struct {
	turn   string
	calls  int
	last   task.NativeReservation
	status port.ReservationStatus
	err    error
	edit   func(*task.NativeReservation)
	after  func()
}

func (r *reservationRoute) Selection() port.CurrentBinding {
	turn := r.turn + "turn"
	return port.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: turn}
}
func (r *reservationRoute) ReserveNative(_ context.Context, in task.NativeReservation) (*port.ReservationReceipt, error) {
	r.calls++
	r.last = in
	if r.after != nil {
		r.after()
	}
	if r.err != nil {
		return nil, r.err
	}
	if r.edit != nil {
		r.edit(&in)
	}
	return &port.ReservationReceipt{Status: r.status, Intent: in}, nil
}

func reservationIntent() reservationct.Intent {
	return reservationct.Intent{OperationID: "operation",
		Binding: reservationct.Binding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"},
		Seal:    reservationct.Seal{Digest: strings.Repeat("a", 64), WorkspaceID: "writer", Root: "/writer", Cwd: "/writer", RootIdentity: reservationct.RootIdentity{Device: "1", Inode: "2"}},
	}
}

func TestReservationKeepsReservedExistingAndUnknownDistinct(t *testing.T) {
	deadline := time.Unix(1900000000, 7)
	for status, want := range map[port.ReservationStatus]reservationct.Status{port.Reserved: reservationct.Reserved, port.Existing: reservationct.Existing} {
		route := &reservationRoute{status: status}
		r, err := NewReservation(route)
		if err != nil {
			t.Fatal(err)
		}
		got, err := r.Reserve(context.Background(), reservationIntent(), deadline)
		if err != nil || got != want || route.last.DeadlineUnixNano != deadline.UnixNano() {
			t.Fatal(got, err, route.last)
		}
	}
	for name, route := range map[string]*reservationRoute{
		"journal failure":  {err: errors.New("private")},
		"unknown status":   {status: "other"},
		"changed intent":   {status: port.Reserved, edit: func(i *task.NativeReservation) { i.Seal.Write = true }},
		"changed deadline": {status: port.Reserved, edit: func(i *task.NativeReservation) { i.DeadlineUnixNano++ }},
	} {
		r, err := NewReservation(route)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := r.Reserve(context.Background(), reservationIntent(), deadline); got != "" || !errors.Is(err, task.ErrUnknown) || route.calls != 1 {
			t.Fatal(name, got, err)
		}
	}
}

func TestReservationRefusesBeforeTheJournal(t *testing.T) {
	route := &reservationRoute{status: port.Reserved}
	r, err := NewReservation(route)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Unix(1900000000, 0)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	var absent *Reservation
	for name, call := range map[string]func() (reservationct.Status, error){
		"nil receiver": func() (reservationct.Status, error) {
			return absent.Reserve(context.Background(), reservationIntent(), deadline)
		},
		"nil context": func() (reservationct.Status, error) { return r.Reserve(nil, reservationIntent(), deadline) },
		"canceled":    func() (reservationct.Status, error) { return r.Reserve(canceled, reservationIntent(), deadline) },
		"zero": func() (reservationct.Status, error) {
			return r.Reserve(context.Background(), reservationIntent(), time.Time{})
		},
		"epoch": func() (reservationct.Status, error) {
			return r.Reserve(context.Background(), reservationIntent(), time.Unix(0, 0))
		},
		"before epoch": func() (reservationct.Status, error) {
			return r.Reserve(context.Background(), reservationIntent(), time.Unix(-1, 0))
		},
		"overflow": func() (reservationct.Status, error) {
			return r.Reserve(context.Background(), reservationIntent(), time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC))
		},
		// This instant wraps UnixNano back to a positive value, so only the
		// round trip refuses it.
		"wrapped positive": func() (reservationct.Status, error) {
			return r.Reserve(context.Background(), reservationIntent(), time.Date(2600, 1, 1, 0, 0, 0, 0, time.UTC))
		},
	} {
		if got, err := call(); got != "" || !errors.Is(err, task.ErrUnknown) {
			t.Fatal(name, got, err)
		}
	}
	if route.calls != 0 {
		t.Fatal("refusal reached the journal")
	}
	ctx, stop := context.WithCancel(context.Background())
	route.after = stop
	if got, err := r.Reserve(ctx, reservationIntent(), deadline); got != "" || !errors.Is(err, task.ErrUnknown) || route.calls != 1 {
		t.Fatal("cancellation during publication became known", got, err)
	}
}

func TestReservationNeedsASelectedRoute(t *testing.T) {
	var typed *reservationRoute
	for _, owner := range []port.SelectedReservation{nil, typed} {
		if r, err := NewReservation(owner); r != nil || err == nil {
			t.Fatal("absent route published", r, err)
		}
	}
}
