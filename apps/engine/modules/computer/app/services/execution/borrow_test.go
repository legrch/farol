package execution_test

import (
	"context"
	"testing"

	executionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestBorrowedIssuerAdmitsOverTheSameCeiling(t *testing.T) {
	f := newFixture(t)
	issuer, err := executionsvc.Issue(f.access, f.tasks, f.clock, f.ceiling.Participant, f.ceiling.Approval)
	if err != nil || issuer == nil {
		t.Fatal(issuer, err)
	}
	for _, borrowed := range []func() (any, string, error){
		func() (any, string, error) {
			l, err := issuer.Admit(context.Background(), authority.Read)
			if err != nil {
				return l, "", err
			}
			return l, l.Binding().TurnID, nil
		},
		func() (any, string, error) {
			l, err := executionsvc.Borrow(f.service).Admit(context.Background(), authority.Read)
			if err != nil {
				return l, "", err
			}
			return l, l.Binding().TurnID, nil
		},
	} {
		lease, turn, err := borrowed()
		if err != nil || lease == nil || turn != "turn-1" {
			t.Fatal(lease, turn, err)
		}
	}
}

// A refusal is never a typed nil behind the interface.
func TestBorrowedIssuerReturnsNoLeaseOrIssuerOnRefusal(t *testing.T) {
	f := newFixture(t)
	if issuer, err := executionsvc.Issue(nil, f.tasks, f.clock, f.ceiling.Participant, f.ceiling.Approval); err == nil || issuer != nil {
		t.Fatal(issuer, err)
	}
	if lease, err := executionsvc.Borrow(f.service).Admit(context.Background(), authority.NetworkUse); err == nil || lease != nil {
		t.Fatal(lease, err)
	}
}
