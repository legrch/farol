//go:build darwin || linux

package session

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/session"
)

func TestFencesConcurrentCoordinators(t *testing.T) {
	dir := root(t)
	stores := []*Store{opened(t, dir), opened(t, dir)}
	answers := make([]session.Admitted, 2)
	var group sync.WaitGroup
	for i, s := range stores {
		group.Add(1)
		go func() {
			defer group.Done()
			request := asked
			if i == 1 {
				request.OperationID = "automatic-atlantic-1"
			}
			var err error
			answers[i], err = s.Admit(ctx, binding, 1, request)
			if err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	winner := slices.IndexFunc(answers, func(a session.Admitted) bool { return a.Grant != nil })
	if winner < 0 {
		t.Fatalf("%+v", answers)
	}
	// The other finds the lease held, or the winner's admission once it is not.
	if other := answers[1-winner]; other.Grant != nil || (other.Conflict != "" && other.Conflict != session.RequestConflict) {
		t.Fatalf("both admitted: %+v", answers)
	}
	check(t, stores[winner].Release(ctx, *answers[winner].Grant))
	again, err := stores[1-winner].Admit(ctx, binding, 1, answers[winner].Admission.Request)
	check(t, err)
	if again.Grant == nil || again.Admission != answers[winner].Admission {
		t.Errorf("%+v", again)
	}
}

func TestRejectsChangesAgainstADurableAdmission(t *testing.T) {
	s := opened(t, root(t))
	check(t, s.Release(ctx, granted(t, s)))
	changed := asked
	changed.OperationID = "automatic-atlantic-1"
	foreign := binding
	foreign.ProviderProfileID = "profile-foreign"
	for _, c := range []struct {
		binding session.Binding
		epoch   int64
		request session.Request
		want    session.Conflict
	}{
		{binding, 1, changed, session.RequestConflict},
		{binding, 2, asked, session.EpochConflict},
		{foreign, 1, asked, session.BindingConflict},
		{binding, 1, session.Request{OperationID: "x", Source: asked.Source, SourceBoundary: "boundary-2"}, session.RequestConflict},
	} {
		got, err := s.Admit(ctx, c.binding, c.epoch, c.request)
		check(t, err)
		if got.Conflict != c.want || got.Grant != nil {
			t.Errorf("%+v want %s", got, c.want)
		}
	}
	// A conflict gave the lease back.
	check(t, s.Release(ctx, granted(t, s)))
	for _, epoch := range []int64{0, -1, largest + 1} {
		_, err := s.Admit(ctx, binding, epoch, asked)
		refusal(t, err, "CONTEXT_ADMISSION_EPOCH_INVALID")
	}
}

// Whatever step of an admission fails, the answer says whether an admission
// record may be there.
func TestAFailedAdmissionIsRefusedUntilARecordMayExist(t *testing.T) {
	fault := errors.New("step failed")
	// Each publication is named by one publish step: lease, epoch, boundary.
	for _, step := range []string{"create", "publish", "directory"} {
		for nth := range 4 {
			dir := root(t)
			s := opened(t, dir)
			check(t, s.directory(s.layout.Epochs(binding)))
			check(t, s.directory(s.layout.Boundaries(binding)))
			seen := 0
			s.disk.around = func(at string, do func() error) error {
				if at == step {
					if seen++; seen == nth+1 {
						return fault
					}
				}
				return do()
			}
			_, err := s.Admit(ctx, binding, 1, asked)
			s.disk.around = nil
			records := matching(files(t, dir), "admissions/")
			switch {
			case err == nil:
				if seen > nth {
					t.Errorf("%s %d: done", step, nth)
				}
			case nth == 0 && step == "create":
				refusal(t, err, "CONTEXT_WRITE_REFUSED")
			case nth == 1 && step == "create":
				refusal(t, err, "CONTEXT_WRITE_REFUSED")
				if len(records) != 0 {
					t.Errorf("refused with %v", records)
				}
			default:
				doubt(t, err, "")
			}
		}
	}
}

func TestAReleaseNeedsTheLeaseItGrants(t *testing.T) {
	s := opened(t, root(t))
	grant := granted(t, s)
	refusal(t, s.Release(ctx, session.Grant{SessionKey: grant.SessionKey, Token: "x"}), "CONTEXT_ADMISSION_LEASE_MISMATCH")
	refusal(t, s.Release(ctx, session.Grant{SessionKey: "x", Token: "x"}), "CONTEXT_ADMISSION_LEASE_KEY_INVALID")
	s.disk.around = func(step string, do func() error) error {
		if step == "parent" {
			return errors.New("no sync")
		}
		return do()
	}
	doubt(t, s.Release(ctx, grant), "no sync")
	s.disk.around = nil
	refusal(t, s.Release(ctx, grant), "CONTEXT_ADMISSION_LEASE_MISSING")
}
