package access

import (
	"context"
	"errors"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// wholeStore records which of the Store's reads and writes was reached.
type wholeStore struct {
	Held
	reached []string
	failure error
}

func (s *wholeStore) Status(context.Context) (Status, error) {
	s.reached = append(s.reached, "status")
	return Status{
		Revision:        7,
		Generation:      3,
		ApprovalPresent: true,
	}, s.failure
}
func (s *wholeStore) Admit(_ context.Context, p repoport.AdmitParticipantParams) (*authority.Participant, error) {
	s.reached = append(s.reached, "admit")
	if p.Revision != 7 || p.Admission.AuthorityID != "authority" {
		return nil, errors.New("changed admission")
	}
	return &authority.Participant{ParticipantID: p.Participant.ParticipantID}, s.failure
}
func (s *wholeStore) WithOwnerApproval(_ context.Context, inspect func(Status, *authority.Approval) error) error {
	s.reached = append(s.reached, "owner")
	return inspect(Status{
		Revision:        8,
		Generation:      4,
		ApprovalPresent: true,
	}, &authority.Approval{OwnerID: "owner"})
}
func (s *wholeStore) UpdateApprovalWithPublication(context.Context, repoport.UpdateApprovalWithPublicationParams) error {
	s.reached = append(s.reached, "renew")
	return s.failure
}

// The publication service reads the Store held when it calls and sees its status
// as a plain value.
func TestPublicationFollowsTheHeldStore(t *testing.T) {
	ctx := context.Background()
	earlier, failure := &wholeStore{}, errors.New("store failure")
	var current Held = earlier
	held := NewPublication(func() Held { return current })
	store := &wholeStore{failure: failure}
	current = store
	if got, err := held.ReadApprovalStatus(ctx); got != (repoport.ApprovalStatus{
		Revision:        7,
		Generation:      3,
		ApprovalPresent: true,
	}) || err != failure {
		t.Fatal(got, err)
	}
	refused := errors.New("refused by inspect")
	if err := held.WithOwnerApproval(ctx, func(status repoport.ApprovalStatus, a *authority.Approval) error {
		if status != (repoport.ApprovalStatus{
			Revision:        8,
			Generation:      4,
			ApprovalPresent: true,
		}) || a.OwnerID != "owner" {
			t.Fatal(status, a)
		}
		return refused
	}); err != refused {
		t.Fatal(err)
	}
	if err := held.UpdateApprovalWithPublication(ctx, repoport.UpdateApprovalWithPublicationParams{
		Approval: repoport.ApprovalParams{
			Revision: 1,
			Approval: authority.Approval{},
		},
		Publish: nil,
	}); err != failure {
		t.Fatal(err)
	}
	if got, err := held.AdmitParticipant(ctx, repoport.AdmitParticipantParams{
		Revision:    7,
		Admission:   authority.Admission{AuthorityID: "authority"},
		Participant: authority.ParticipantAdmission{ParticipantID: "participant"},
	}); got == nil || got.ParticipantID != "participant" || err != failure {
		t.Fatal(got, err)
	}
	if strings.Join(store.reached, ",") != "status,owner,renew,admit" || len(earlier.reached) != 0 {
		t.Fatal(store.reached, earlier.reached)
	}
	if held.OutcomeUnknown(failure) || !held.OutcomeUnknown(&CommitFailure{Unknown: true}) {
		t.Fatal("outcome classification")
	}
}
