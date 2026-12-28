package reservation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	reservationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/reservation"
)

type reservationRoute struct {
	turn   string
	calls  int
	last   task.NativeReservation
	status repo.ReservationStatus
	err    error
	edit   func(*task.NativeReservation)
	after  func()
}

func (r *reservationRoute) Selection() task.CurrentBinding {
	// Reading a field makes a typed-nil route unable to name a selection.
	return task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: r.turn + "turn"}
}
func (r *reservationRoute) ReserveNative(_ context.Context, in task.NativeReservation) (*repo.ReservationReceipt, error) {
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
	return &repo.ReservationReceipt{Status: r.status, Intent: in}, nil
}

type refusal struct{ code string }

func (r *refusal) Error() string { return r.code }

func refuse(code string) error { return &refusal{code} }

// selected builds the adapter as composition does, over the route's own
// published contract.
func selected(owner repo.SelectedReservation) (*Reservation, error) {
	contract, err := reservationct.New(owner)
	return New(contract, err, refuse)
}

func reservationIntent(deadline time.Time) process.Intent {
	return process.Intent{OperationID: "operation",
		Binding:  authority.Binding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1}, ParticipantID: "participant", TurnID: "turn"},
		Seal:     process.Seal{Digest: strings.Repeat("a", 64), WorkspaceID: "writer", Root: "/writer", Cwd: "/writer/deeper", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}, Write: true},
		Deadline: deadline}
}

func refusedAs(err error, code string) bool {
	var out *refusal
	return errors.As(err, &out) && out.code == code
}

func TestReservationMapsEveryValueOfTheIntent(t *testing.T) {
	route := &reservationRoute{status: repo.Reserved}
	r, err := selected(route)
	if err != nil {
		t.Fatal(err)
	}
	// A monotonic reading must survive into the receipt's own intent.
	deadline := time.Now().Add(time.Hour)
	in := reservationIntent(deadline)
	if out, err := r.Reserve(context.Background(), in); err != nil || out == nil || out.Intent != in {
		t.Fatal(out, err)
	}
	want := task.NativeReservation{OperationID: "operation",
		Admission: task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"},
		Seal:      task.NativeSeal{Digest: strings.Repeat("a", 64), WorkspaceID: "writer", Root: "/writer", Cwd: "/writer/deeper", RootIdentity: task.NativeRootIdentity{Device: "1", Inode: "2"}, Write: true}, DeadlineUnixNano: deadline.UnixNano()}
	if route.last != want {
		t.Fatalf("intent %+v", route.last)
	}
}

func TestReservationKeepsReservedExistingAndUnknownDistinct(t *testing.T) {
	deadline := time.Unix(1900000000, 7)
	for status, want := range map[repo.ReservationStatus]computerrepo.ReservationStatus{repo.Reserved: computerrepo.Reserved, repo.Existing: computerrepo.Existing} {
		route := &reservationRoute{status: status}
		r, err := selected(route)
		if err != nil {
			t.Fatal(err)
		}
		got, err := r.Reserve(context.Background(), reservationIntent(deadline))
		if err != nil || got == nil || got.Status != want || route.last.DeadlineUnixNano != deadline.UnixNano() {
			t.Fatal(got, err, route.last)
		}
	}
	for name, route := range map[string]*reservationRoute{
		"journal failure":  {err: errors.New("private")},
		"unknown status":   {status: "other"},
		"changed intent":   {status: repo.Reserved, edit: func(i *task.NativeReservation) { i.Seal.Write = false }},
		"changed deadline": {status: repo.Reserved, edit: func(i *task.NativeReservation) { i.DeadlineUnixNano++ }},
	} {
		r, err := selected(route)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := r.Reserve(context.Background(), reservationIntent(deadline)); got != nil || !refusedAs(err, "TASK_RUNTIME_RESERVATION_UNKNOWN") || route.calls != 1 {
			t.Fatal(name, got, err)
		}
	}
}

func TestReservationRefusesBeforeTheJournal(t *testing.T) {
	route := &reservationRoute{status: repo.Reserved}
	r, err := selected(route)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Unix(1900000000, 0)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx      context.Context
		deadline time.Time
	}{
		"nil context":  {nil, deadline},
		"canceled":     {canceled, deadline},
		"zero":         {context.Background(), time.Time{}},
		"epoch":        {context.Background(), time.Unix(0, 0)},
		"before epoch": {context.Background(), time.Unix(-1, 0)},
		"overflow":     {context.Background(), time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)},
		// This instant wraps UnixNano back to a positive value, so only the
		// round trip refuses it.
		"wrapped positive": {context.Background(), time.Date(2600, 1, 1, 0, 0, 0, 0, time.UTC)},
	} {
		if got, err := r.Reserve(c.ctx, reservationIntent(c.deadline)); got != nil || !refusedAs(err, "TASK_RUNTIME_RESERVATION_UNKNOWN") {
			t.Fatal(name, got, err)
		}
	}
	// An absent adapter is unknown too, under the reservation's own failure.
	var absent *Reservation
	for _, a := range []*Reservation{absent, {}} {
		got, err := a.Reserve(context.Background(), reservationIntent(deadline))
		var failed *reservationct.Failure
		if got != nil || !errors.As(err, &failed) || failed.Code != "TASK_RUNTIME_RESERVATION_UNKNOWN" {
			t.Fatal("absent adapter published", got, err)
		}
	}
	if route.calls != 0 {
		t.Fatal("refusal reached the journal")
	}
	ctx, stop := context.WithCancel(context.Background())
	route.after = stop
	if got, err := r.Reserve(ctx, reservationIntent(deadline)); got != nil || !refusedAs(err, "TASK_RUNTIME_RESERVATION_UNKNOWN") || route.calls != 1 {
		t.Fatal("cancellation during publication became known", got, err)
	}
}

func TestReservationNeedsASelectedRoute(t *testing.T) {
	var typed *reservationRoute
	for _, owner := range []repo.SelectedReservation{nil, typed} {
		if r, err := selected(owner); r != nil || !refusedAs(err, "TASK_RUNTIME_RESERVATION_UNAVAILABLE") {
			t.Fatal("absent route published", r, err)
		}
	}
	for _, opened := range []error{nil, errors.New("private")} {
		var contract *reservationct.Contract
		if opened != nil {
			contract = new(reservationct.Contract)
		}
		if r, err := New(contract, opened, refuse); r != nil || !refusedAs(err, "TASK_RUNTIME_RESERVATION_UNAVAILABLE") {
			t.Fatal("unopened reservation published", r, err)
		}
	}
}
