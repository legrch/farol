package process

import (
	"context"
	"errors"
	"testing"

	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestOpenAdaptsOnlyAnOpenedContract(t *testing.T) {
	s := Selection{"operation", "runtime", "session", "model", "authority"}
	if c, err := Open(Lease{}, s); c != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(c, err)
	}
	refused := errors.New("controlled composition refusal")
	if c, err := Open(Lease{Open: func() (*computer.Contract, error) { return new(computer.Contract), refused }}, s); c != nil || err != refused {
		t.Fatal(c, err)
	}
	if c, err := Open(Lease{Open: func() (*computer.Contract, error) { return nil, nil }}, s); c != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(c, err)
	}
	c, err := Open(Lease{Open: func() (*computer.Contract, error) { return new(computer.Contract), nil }}, s)
	if err != nil || c.Selection() != s {
		t.Fatal(c, err)
	}
}

type scriptedAdmission struct {
	out *computer.Lease
	err error
}

func (a scriptedAdmission) Admit(context.Context) (*computer.Lease, error) { return a.out, a.err }

func TestAdmitMapsEveryValueAndOpensThePublishedLease(t *testing.T) {
	refused := errors.New("controlled admission refusal")
	if lease, err := Admit(scriptedAdmission{err: refused})(context.Background()); err != refused || lease.Open != nil || lease.AuthorityID != "" || lease.Scope != (task.AdmissionBinding{}) {
		t.Fatal(lease, err)
	}
	contract, opened := new(computer.Contract), 0
	lease, err := Admit(scriptedAdmission{out: &computer.Lease{AuthorityID: "authority", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 4, ParticipantID: "participant", TurnID: "turn",
		Open: func() (*computer.Contract, error) { opened++; return contract, nil }}})(context.Background())
	want := task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 4, ParticipantID: "participant", TurnID: "turn"}
	if err != nil || lease.AuthorityID != "authority" || lease.Scope != want || opened != 0 {
		t.Fatal(lease, err)
	}
	if out, err := lease.Open(); err != nil || out != contract || opened != 1 {
		t.Fatal(out, err)
	}
}
