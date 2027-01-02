//go:build darwin || linux

package session

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/tests/support/retained"
)

func TestFencesConcurrentCoordinators(t *testing.T) {
	dir := root(t)
	stores := []*Repo{opened(t, dir), opened(t, dir)}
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
			answers[i], err = s.AdmitAttempt(ctx, session.Admission{
				Binding:     binding,
				SourceEpoch: 1,
				Request:     request,
			})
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
	check(t, stores[winner].ReleaseGrant(ctx, *answers[winner].Grant))
	again, err := stores[1-winner].AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     answers[winner].Admission.Request,
	})
	check(t, err)
	if again.Grant == nil || again.Admission != answers[winner].Admission {
		t.Errorf("%+v", again)
	}
}

func TestRejectsChangesAgainstADurableAdmission(t *testing.T) {
	s := opened(t, root(t))
	check(t, s.ReleaseGrant(ctx, granted(t, s)))
	// The session holds the compaction: without one the admission is withdrawn.
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  requestedSession(t, session.New(binding), asked),
		Grant: nil,
	}))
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
		{binding, 1, session.Request{
			OperationID:    "x",
			Source:         asked.Source,
			SourceBoundary: "boundary-2",
		}, session.RequestConflict},
	} {
		got, err := s.AdmitAttempt(ctx, session.Admission{
			Binding:     c.binding,
			SourceEpoch: c.epoch,
			Request:     c.request,
		})
		check(t, err)
		if got.Conflict != c.want || got.Grant != nil {
			t.Errorf("%+v want %s", got, c.want)
		}
	}
	// A conflict gave the lease back.
	check(t, s.ReleaseGrant(ctx, granted(t, s)))
	for _, epoch := range []int64{0, -1, disk.Largest + 1} {
		_, err := s.AdmitAttempt(ctx, session.Admission{
			Binding:     binding,
			SourceEpoch: epoch,
			Request:     asked,
		})
		refusal(t, err, "CONTEXT_ADMISSION_EPOCH_INVALID")
	}
}

// The admission that a compaction which left nothing gives up takes its kept
// original with it, except the one the next admission is asked from.
func TestAWithdrawnAdmissionTakesItsOriginal(t *testing.T) {
	for _, c := range []struct {
		name string
		next string
		kept bool
	}{{"another compaction", "automatic-atlantic-1", false}, {"the same operation", asked.OperationID, true}} {
		t.Run(c.name, func(t *testing.T) {
			s := opened(t, root(t))
			laid(t, disk.Keyed(s.layout.Originals(binding), asked.OperationID), retained.Original(session.Original{
				OperationID:    asked.OperationID,
				Binding:        binding,
				Source:         asked.Source,
				SourceBoundary: asked.SourceBoundary,
				Variant:        session.CompactionItem,
				History:        []any{},
			}))
			check(t, s.ReleaseGrant(ctx, granted(t, s)))
			next := asked
			next.OperationID, next.SourceBoundary = c.next, "boundary-2"
			got, err := s.AdmitAttempt(ctx, session.Admission{
				Binding:     binding,
				SourceEpoch: 1,
				Request:     next,
			})
			check(t, err)
			if got.Grant == nil {
				t.Fatalf("%+v", got)
			}
			check(t, s.ReleaseGrant(ctx, *got.Grant))
			storedOriginal, err := s.FindOriginal(ctx, repoport.TraceParams{
				Binding:     binding,
				OperationID: asked.OperationID,
			})
			found := storedOriginal != nil
			check(t, err)
			if found != c.kept {
				t.Error(found)
			}
		})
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
			s.disk = disk.Over(func(at string, do func() error) error {
				if at == step {
					if seen++; seen == nth+1 {
						return fault
					}
				}
				return do()
			})
			_, err := s.AdmitAttempt(ctx, session.Admission{
				Binding:     binding,
				SourceEpoch: 1,
				Request:     asked,
			})
			s.disk = disk.Over(disk.Direct)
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
			if err != nil {
				retried(t, s)
			}
		}
	}
}

func TestAReleaseNeedsTheLeaseItGrants(t *testing.T) {
	s := opened(t, root(t))
	grant := granted(t, s)
	refusal(t, s.ReleaseGrant(ctx, session.Grant{
		SessionKey: grant.SessionKey,
		Token:      "x",
	}), "CONTEXT_ADMISSION_LEASE_MISMATCH")
	refusal(t, s.ReleaseGrant(ctx, session.Grant{
		SessionKey: "x",
		Token:      "x",
	}), "CONTEXT_ADMISSION_LEASE_KEY_INVALID")
	s.disk = disk.Over(func(step string, do func() error) error {
		if step == "parent" {
			return errors.New("no sync")
		}
		return do()
	})
	doubt(t, s.ReleaseGrant(ctx, grant), "no sync")
	s.disk = disk.Over(disk.Direct)
	refusal(t, s.ReleaseGrant(ctx, grant), "CONTEXT_ADMISSION_LEASE_MISSING")
}

// retried requires the process that failed to admit to go on once the fault is
// gone: a lease it may have left is its own.
func retried(t *testing.T, s *Repo) {
	t.Helper()
	got, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	check(t, err)
	if got.Grant == nil || got.Conflict != "" {
		t.Errorf("retry: %+v", got)
		return
	}
	check(t, s.ReleaseGrant(ctx, *got.Grant))
}

// A release that could not be done, after a failed admission or on its own,
// leaves a lease this process takes back.
func TestALeaseThatCouldNotBeReleasedIsTakenBack(t *testing.T) {
	s := opened(t, root(t))
	s.patience = 20 * time.Millisecond
	check(t, s.directory(s.layout.Epochs(binding)))
	var unlock func()
	hold := func() {
		held, err := s.disk.Hold(ctx, s.layout.Root, time.Second)
		check(t, err)
		unlock = held
	}
	created := 0
	s.disk = disk.Over(func(step string, do func() error) error {
		// The second record created is the first admission, after the lease.
		if step == "create" {
			if created++; created == 2 {
				hold()
				return errors.New("disk full")
			}
		}
		return do()
	})
	_, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	doubt(t, err, "")
	s.disk = disk.Over(disk.Direct)
	unlock()
	retried(t, s)

	grant := granted(t, s)
	hold()
	refusal(t, s.ReleaseGrant(ctx, grant), "CONTEXT_ADMISSION_CONTENTION")
	unlock()
	retried(t, s)
	// A lease this process does hold stays busy.
	grant = granted(t, s)
	got, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	check(t, err)
	if got.Grant != nil {
		t.Errorf("twice: %+v", got)
	}
	check(t, s.ReleaseGrant(ctx, grant))
}
