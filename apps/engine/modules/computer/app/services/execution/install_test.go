package execution

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestAdmissionReadsTheRootOnlyWhenAsked(t *testing.T) {
	called := false
	refused := errors.New("route refused")
	admit := Admission(nil, func() repo.AccessRepository { called = true; return nil }, func() store.Files { return nil }, nil, func(error) error { return refused })
	if called {
		t.Fatal("read during construction")
	}
	if got, err := admit(nil, authority.Participant{}, authority.Approval{}); err != refused || got.Install != nil || !called {
		t.Fatal(got, err)
	}
}

func TestForSlotCarriesTheParticipantAndApproval(t *testing.T) {
	seal := connectordomain.ExecutionCeiling{}
	seal.Participant.ParticipantID = "selected"
	seal.Approval.OwnerID = "owner"
	if got := ForSlot(seal); !reflect.DeepEqual(got, Ceiling(seal)) {
		t.Fatal(got)
	}
}

func TestRefusedExecutionReturnsNoTypedLease(t *testing.T) {
	refusal := errors.New("route lost")
	route := &Route{BeforeAdmission: func(context.Context) error { return refusal }}
	if lease, err := route.AdmitExecution(t.Context(), authority.List); err != refusal || lease != nil {
		t.Fatal(lease, err)
	}
}
