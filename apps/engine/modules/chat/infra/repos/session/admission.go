package session

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const (
	admissionEpoch = document.Code("CONTEXT_ADMISSION_EPOCH_INVALID")
	admissionRace  = document.Code("CONTEXT_ADMISSION_RACE")
)

func (s *Repo) admission(path string) (session.Admission, bool, error) {
	return record(s, path, s.limits.AdmissionClass(), document.DecodeAdmission)
}

// admissionFiles are the two records of one admitted compaction: by its source
// boundary and by its epoch.
func (s *Repo) admissionFiles(a session.Admission) (string, string) {
	return filepath.Join(s.layout.Boundaries(a.Binding), document.BoundaryKey(a.Request.Source, a.Request.SourceBoundary)+".json"),
		filepath.Join(s.layout.Epochs(a.Binding), disk.EpochName(a.SourceEpoch))
}

// AdmitAttempt takes the lease of the session and admits one compaction for its source
// epoch and boundary, once for all processes and restarts. A busy lease answers
// without a grant; a compaction other than the admitted one answers with the
// difference and releases the lease.
func (s *Repo) AdmitAttempt(ctx context.Context, asked session.Admission) (session.Admitted, error) {
	var none session.Admitted
	if err := begin(ctx); err != nil {
		return none, err
	}
	if asked.SourceEpoch < 1 || asked.SourceEpoch > disk.Largest {
		return none, refused(admissionEpoch)
	}
	// Deletion of the task reads and removes what is written here.
	defer s.owner(asked.Binding)()
	if err := s.directory(s.layout.Task(asked.Binding)); err != nil {
		return none, err
	}
	grant, err := s.acquire(ctx, asked.Binding)
	if err != nil || grant == nil {
		return none, err
	}
	answer, written, err := s.admit(asked)
	if err == nil && answer.Conflict == "" {
		answer.Grant = grant
		return answer, nil
	}
	released := s.release(context.WithoutCancel(ctx), *grant)
	switch {
	case written:
		return none, unproven(err)
	case released == nil:
		return answer, err
	case err == nil:
		err = released
	}
	// The lease is still there: the first failure is the answer.
	return none, unproven(err)
}

// admit writes the admission records that are not there yet, and reports
// whether it wrote one or may have.
func (s *Repo) admit(asked session.Admission) (session.Admitted, bool, error) {
	var none session.Admitted
	for _, directory := range []string{
		filepath.Dir(s.layout.Epochs(asked.Binding)), s.layout.Boundaries(asked.Binding), s.layout.Epochs(asked.Binding),
	} {
		if err := s.directory(directory); err != nil {
			return none, false, err
		}
	}
	if err := s.withdraw(asked); err != nil {
		return none, false, err
	}
	boundary, epoch := s.admissionFiles(asked)
	var absent []string
	for _, path := range []string{boundary, epoch} {
		admitted, found, err := s.admission(path)
		if err != nil {
			return none, false, err
		}
		if !found {
			absent = append(absent, path)
		} else if conflict := admitted.Conflict(asked); conflict != "" {
			return session.Admitted{Conflict: conflict}, false, nil
		}
	}
	data, err := document.EncodeAdmission(asked)
	if err != nil {
		return none, false, refused(err)
	}
	written := false
	// TypeScript writes the epoch record before the boundary record.
	for i := len(absent) - 1; i >= 0; i-- {
		created, err := s.create(absent[i], s.limits.AdmissionClass(), data, nil)
		written = written || created || unknown(err)
		if err == nil && !created {
			err = refused(admissionRace)
		}
		if err != nil {
			return none, written, err
		}
	}
	for _, path := range []string{boundary, epoch} {
		if err := s.settled(path); err != nil {
			return none, written, err
		}
	}
	return session.Admitted{Admission: asked}, written, nil
}

// withdraw removes the records of another compaction of this epoch that was
// abandoned: only one can be admitted for an epoch. The epoch record goes
// last, as it is what finds the other one.
func (s *Repo) withdraw(asked session.Admission) error {
	_, epoch := s.admissionFiles(asked)
	held, found, err := s.admission(epoch)
	if err != nil || !found || held.Conflict(asked) == "" {
		return err
	}
	current, found, err := s.load(asked.Binding)
	if err != nil {
		return err
	}
	abandoned, err := s.abandoned(asked.Binding, current, found, held)
	if err != nil || !abandoned {
		return err
	}
	// Its kept original goes with it, unless the next one is asked from it.
	if operation := held.Request.OperationID; operation != asked.Request.OperationID {
		if err := s.remove(disk.Keyed(s.layout.Originals(held.Binding), operation)); err != nil {
			return err
		}
	}
	boundary, _ := s.admissionFiles(held)
	if err := s.remove(boundary); err != nil {
		return err
	}
	return s.remove(epoch)
}

// abandoned reports that an admitted compaction of a context left nothing. The
// session is stored before anything is asked, so one that was never stored
// asked nothing; an attempt or a summary kept for the compaction says otherwise
// all the same.
func (s *Repo) abandoned(binding session.Binding, current session.Session, stored bool, admitted session.Admission) (bool, error) {
	if !stored {
		current = session.New(binding)
	}
	if !current.Abandoned(admitted) {
		return false, nil
	}
	operation := admitted.Request.OperationID
	_, attempted, err := s.attempt(disk.Keyed(s.layout.Attempts(binding), operation), binding)
	if err != nil || attempted {
		return false, err
	}
	_, summarized, err := s.summary(disk.Keyed(s.layout.Summaries(binding), operation), binding)
	return !summarized && err == nil, err
}

// ReleaseGrant gives back a lease this holder still has. A release that fails has
// given the lease up all the same: the next Admit of this process takes it back.
func (s *Repo) ReleaseGrant(ctx context.Context, grant session.Grant) error {
	if err := begin(ctx); err != nil {
		return err
	}
	path, err := s.layout.Lease(grant.SessionKey)
	if err != nil {
		return refused(err)
	}
	defer s.locked(filepath.Join(filepath.Dir(path), ".context-owner"))()
	return s.release(ctx, grant)
}

func (s *Repo) release(ctx context.Context, grant session.Grant) error {
	path, err := s.layout.Lease(grant.SessionKey)
	if err != nil {
		return refused(err)
	}
	unlock, err := s.disk.Hold(ctx, s.layout.Root, s.patience)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return refused(leaseMissing)
	case err != nil:
		return refused(err)
	case unlock == nil:
		s.unsettled.Store(path, grant.Token)
		return refused(contention)
	}
	defer unlock()
	lease, _, found, err := s.readLease(path)
	switch {
	case err != nil:
		s.unsettled.Store(path, grant.Token)
		return err
	case !found:
		return refused(leaseMissing)
	case lease.Token != grant.Token:
		return refused(leaseMismatch)
	}
	if err := os.Remove(path); err != nil {
		s.unsettled.Store(path, grant.Token)
		return refused(err)
	}
	return s.settled(path)
}
