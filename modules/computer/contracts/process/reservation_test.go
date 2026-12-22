package process

import (
	"context"
	"errors"
	"testing"
	"time"

	computerport "github.com/legrch/farol/modules/computer/app/port"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

type publicationScript struct {
	out  *ReservationResponse
	err  error
	last ReservationRequest
}

func (p *publicationScript) Reserve(_ context.Context, in ReservationRequest) (*ReservationResponse, error) {
	p.last = in
	return p.out, p.err
}

func reservationIntent() processsvc.Intent {
	return processsvc.Intent{OperationID: "operation",
		Binding:  computerport.TaskBinding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 3}, ParticipantID: "participant", TurnID: "turn"},
		Seal:     processsvc.Seal{Digest: "digest", WorkspaceID: "writer", Root: "/writer", Cwd: "/writer/deeper", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}, Write: true},
		Deadline: time.Now().Add(time.Hour)}
}

func TestReservationPublishesEveryValueAndReturnsTheCallersIntent(t *testing.T) {
	in := reservationIntent()
	for status, want := range map[ReservationStatus]processsvc.ReservationStatus{Reserved: processsvc.Reserved, Existing: processsvc.Existing, "other": "", "": ""} {
		p := &publicationScript{out: &ReservationResponse{Status: status}}
		out, err := NewReservation(p).Reserve(context.Background(), in)
		if err != nil || out == nil || out.Status != want || out.Intent != in {
			t.Fatal(status, out, err)
		}
		sent := ReservationRequest{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 3, ParticipantID: "participant", TurnID: "turn",
			Digest: "digest", WorkspaceID: "writer", Root: "/writer", Cwd: "/writer/deeper", Device: "1", Inode: "2", Write: true, Deadline: in.Deadline}
		if p.last != sent {
			t.Fatalf("request %+v", p.last)
		}
	}
}

// A failure or a missing reply yields no receipt, which the process service
// holds as unknown.
func TestReservationGivesNoReceiptWithoutAnAnswer(t *testing.T) {
	refused := errors.New("controlled publication failure")
	for name, p := range map[string]*publicationScript{
		"failure":             {err: refused},
		"failure with status": {out: &ReservationResponse{Status: Reserved}, err: refused},
		"no reply":            {},
	} {
		out, err := NewReservation(p).Reserve(context.Background(), reservationIntent())
		if out != nil || err != p.err {
			t.Fatal(name, out, err)
		}
	}
}

// Without a publication nothing was proven either way, so the launch intent is
// unknown and no receipt exists.
func TestReservationWithoutAPublicationIsUnknown(t *testing.T) {
	for name, r := range map[string]*Reservation{"nil": nil, "zero": {}, "no publication": NewReservation(nil)} {
		out, err := r.Reserve(context.Background(), reservationIntent())
		var failure *Failure
		if out != nil || !errors.As(err, &failure) || failure.Code != "PROCESS_RESERVATION_UNKNOWN" || failure.Outcome != "outcome_unknown" || failure.Retry != "never" {
			t.Fatal(name, out, err)
		}
	}
}
