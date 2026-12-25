package access

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// bareStore has none of the Store's optional publication reads and writes.
type bareStore struct{ Held }

// wholeStore has all of them and records which one was reached.
type wholeStore struct {
	bareStore
	reached []string
	failure error
}

func (s *wholeStore) Status(context.Context) (Status, error) {
	s.reached = append(s.reached, "status")
	return Status{Revision: 7, Generation: 3, ApprovalPresent: true}, s.failure
}
func (s *wholeStore) Admit(_ context.Context, revision uint64, admission authority.Admission, participant authority.ParticipantAdmission) (*authority.Participant, error) {
	s.reached = append(s.reached, "admit")
	if revision != 7 || admission.AuthorityID != "authority" {
		return nil, errors.New("changed admission")
	}
	return &authority.Participant{ParticipantID: participant.ParticipantID}, s.failure
}
func (s *wholeStore) WithOwnerApproval(_ context.Context, inspect func(Status, *authority.Approval) error) error {
	s.reached = append(s.reached, "owner")
	return inspect(Status{Revision: 8, Generation: 4, ApprovalPresent: true}, &authority.Approval{OwnerID: "owner"})
}
func (s *wholeStore) UpdateApprovalWithPublication(context.Context, uint64, authority.Approval, func(func() error) error) error {
	s.reached = append(s.reached, "renew")
	return s.failure
}
func (s *wholeStore) TransitionEffectSnapshot(context.Context, string, journal.Phase, journal.Receipt) (Status, error) {
	s.reached = append(s.reached, "transition")
	return Status{Revision: 9, Generation: 5}, s.failure
}

// The publication service reads the Store held when it
// calls, sees its status as a plain value, and is refused each optional
// capability the Store lacks.
func TestPublicationFollowsTheHeldStoreAndRefusesWhatItLacks(t *testing.T) {
	ctx := context.Background()
	var current Held = bareStore{}
	unavailable := errors.New("unavailable")
	held := NewPublication(func() Held { return current }, func() error { return unavailable })
	if held.Renewable() {
		t.Fatal("renewable without the renewal publication")
	}
	if err := held.WithOwnerApproval(ctx, func(repo.ApprovalStatus, *authority.Approval) error { t.Fatal("inspected"); return nil }); err != unavailable {
		t.Fatal(err)
	}
	if err := held.UpdateApprovalWithPublication(ctx, 1, authority.Approval{}, nil); err != unavailable {
		t.Fatal(err)
	}
	if got, err := held.TransitionEffectSnapshot(ctx, "original", "", journal.Receipt{}); got != (repo.ApprovalStatus{}) || err != unavailable {
		t.Fatal(got, err)
	}
	failure := errors.New("store failure")
	store := &wholeStore{failure: failure}
	current = store
	if !held.Renewable() {
		t.Fatal("renewal publication unseen")
	}
	if got, err := held.Status(ctx); got != (repo.ApprovalStatus{Revision: 7, Generation: 3, ApprovalPresent: true}) || err != failure {
		t.Fatal(got, err)
	}
	refused := errors.New("refused by inspect")
	if err := held.WithOwnerApproval(ctx, func(status repo.ApprovalStatus, a *authority.Approval) error {
		if status != (repo.ApprovalStatus{Revision: 8, Generation: 4, ApprovalPresent: true}) || a.OwnerID != "owner" {
			t.Fatal(status, a)
		}
		return refused
	}); err != refused {
		t.Fatal(err)
	}
	if err := held.UpdateApprovalWithPublication(ctx, 1, authority.Approval{}, nil); err != failure {
		t.Fatal(err)
	}
	if got, err := held.TransitionEffectSnapshot(ctx, "original", "", journal.Receipt{}); got != (repo.ApprovalStatus{Revision: 9, Generation: 5}) || err != failure {
		t.Fatal(got, err)
	}
	if got, err := held.Admit(ctx, 7, authority.Admission{AuthorityID: "authority"}, authority.ParticipantAdmission{ParticipantID: "participant"}); got == nil || got.ParticipantID != "participant" || err != failure {
		t.Fatal(got, err)
	}
	if strings.Join(store.reached, ",") != "status,owner,renew,transition,admit" {
		t.Fatal(store.reached)
	}
	if held.OutcomeUnknown(failure) || !held.OutcomeUnknown(&CommitFailure{Unknown: true}) {
		t.Fatal("outcome classification")
	}
}
