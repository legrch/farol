// Package fence is the owner of the Computer execution fence: the phase during
// which no Computer tool may run, and the shell commands whose end is not yet
// proven. One Service is one owner: the shell markers it reserved admit its own
// work and nobody else's.
//
// An admission covers one call, while it runs. A command that runs on after the
// call that started it has returned holds none, and the product reserves no
// marker for it, so a summary phase can be raised beside such a command.
package fence

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// patience is how long a raise waits for another one.
const patience = 30 * time.Second

type Service struct {
	files    repo.Fence
	now      func() time.Time
	patience time.Duration

	// turn guards owned and readers: one value in it is the right to read or
	// change them.
	turn    chan struct{}
	owned   map[string]bool
	readers readers
	yield   time.Duration
	// draining says, under turn, that a drain takes or holds the fence.
	draining bool
}

func New(files repo.Fence, now func() time.Time) *Service {
	return &Service{files: files, now: now, patience: patience, turn: make(chan struct{}, 1), owned: map[string]bool{},
		readers: readers{under: map[*reader]struct{}{}, takers: map[*taker]struct{}{}}, yield: yield}
}

func (s *Service) owns(name string) bool {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	return s.owned[name]
}

func (s *Service) keep(name string, owned bool) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	if owned {
		s.owned[name] = true
	} else {
		delete(s.owned, name)
	}
}

// admit judges the directory. A directory that cannot be listed fences.
func (s *Service) admit() error {
	names, _, err := s.files.Entries()
	if err != nil {
		return domain.ErrUnread
	}
	return domain.Admit(names, s.owns, func(name string) domain.Entry {
		_, entry := s.files.Inspect(name)
		return entry
	})
}

type AcquireCommand struct {
	// GiveWay, where set, says that the call only reads. It is called with the
	// reason when someone takes the fence alone, and the call has to end then.
	GiveWay func(why error)
}

// AcquireResult holds the fence open for one Computer effect: no phase can be
// raised until the lock is released.
type AcquireResult struct{ Lock repo.FenceLock }

// Acquire refuses with the code the tool answers: a phase is active, or the
// fence cannot be read.
func (s *Service) Acquire(ctx context.Context, command AcquireCommand) (*AcquireResult, error) {
	if command.GiveWay == nil {
		return s.acquire(ctx)
	}
	joined, err := s.join(ctx, command.GiveWay)
	if err != nil {
		return nil, err
	}
	admitted, err := s.acquire(ctx)
	if err != nil {
		s.leave(joined)
		return nil, err
	}
	admitted.Lock = read{admitted.Lock, func() { s.leave(joined) }}
	return admitted, nil
}

func (s *Service) acquire(ctx context.Context) (*AcquireResult, error) {
	lock, busy, err := s.files.Admission(ctx, false)
	switch {
	case err != nil:
		return nil, domain.ErrUnread
	case busy:
		return nil, s.holder()
	}
	if err := s.admit(); err != nil {
		// A refusal whose own admission stays held is no plain refusal.
		if failed := lock.Release(); failed != nil {
			return nil, errors.Join(domain.ErrRelease, err, failed)
		}
		return nil, err
	}
	return &AcquireResult{Lock: lock}, nil
}

type StandingQuery struct{}

// StandingResult says whether a record of a summary phase is on disk, readable
// or not.
type StandingResult struct{ Recorded bool }

// Standing reads the names alone. A directory that cannot be listed answers
// nothing.
func (s *Service) Standing(_ context.Context, _ StandingQuery) (*StandingResult, error) {
	names, _, err := s.files.Entries()
	if err != nil {
		return nil, domain.ErrUnread
	}
	return &StandingResult{Recorded: slices.ContainsFunc(names, domain.Recorded)}, nil
}

type RaiseCommand struct{ Operation domain.Operation }

type RaiseResult struct{}

// Raise fences execution for one operation. An unknown outcome counts as
// raised. The wait for the right to raise ends with the caller's context, as
// nothing is written yet; from then on the work is finished whatever the caller
// does.
func (s *Service) Raise(ctx context.Context, cmd RaiseCommand) (*RaiseResult, error) {
	if err := s.raise(ctx, cmd.Operation); err != nil {
		return nil, err
	}
	return &RaiseResult{}, nil
}

func (s *Service) raise(ctx context.Context, operation domain.Operation) (err error) {
	mutation, err := s.files.Mutation(ctx, s.patience)
	if err != nil {
		return domain.Refused(err)
	}
	defer func() { err = released(err, mutation) }()
	ctx = context.WithoutCancel(ctx)
	record := domain.Record{Operation: operation, RaisedAt: s.now().UTC().Format("2006-01-02T15:04:05.000Z")}
	if !record.Valid() {
		return domain.ErrRecord
	}
	lock, err := s.exclusive(ctx, domain.ErrActive)
	if err != nil {
		return err
	}
	defer func() { err = released(err, lock) }()
	names, _, err := s.files.Entries()
	if err != nil {
		return domain.Refused(err)
	}
	for _, name := range names {
		if domain.Marked(name) {
			return domain.ErrShell
		}
	}
	return domain.Refused(s.files.Write(record))
}

// changed classifies a failure by whether anything had already changed.
func changed(err error, done bool) error {
	if done {
		return domain.Doubtful(err)
	}
	return domain.Refused(err)
}

// released reports a lock that could not be given up: the change under it may
// stand, so nothing about it is claimed.
func released(err error, lock repo.FenceLock) error {
	if failed := lock.Release(); failed != nil {
		return domain.Doubtful(errors.Join(err, failed))
	}
	return err
}

// holder is the refusal of an admission while another holds the fence alone.
func (s *Service) holder() error {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	if s.draining {
		return domain.ErrDraining
	}
	return domain.ErrActive
}

func (s *Service) drains(on bool) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	s.draining = on
}

// exclusive takes the fence alone, ending the calls that only read, which are
// told why.
func (s *Service) exclusive(ctx context.Context, why error) (repo.FenceLock, error) {
	defer s.clear(ctx, why)()
	lock, busy, err := s.files.Admission(ctx, true)
	if err != nil {
		return nil, domain.Refused(err)
	}
	if busy {
		return nil, domain.ErrBusy
	}
	return lock, nil
}

type LowerCommand struct{ OperationID string }

type LowerResult struct{}

// Lower removes the record of exactly this operation.
func (s *Service) Lower(_ context.Context, cmd LowerCommand) (*LowerResult, error) {
	removed, err := s.files.Remove(domain.Name(cmd.OperationID))
	if err != nil {
		return nil, changed(err, removed)
	}
	if removed {
		if err := s.files.Sync(); err != nil {
			return nil, domain.Doubtful(err)
		}
	}
	return &LowerResult{}, nil
}

type ReleaseCommand struct{ TaskID string }

type ReleaseResult struct{}

// Release lowers every phase a task raised, for the owner that ends the task.
// A record it cannot read stays.
func (s *Service) Release(_ context.Context, cmd ReleaseCommand) (*ReleaseResult, error) {
	names, _, err := s.files.Entries()
	if err != nil {
		return nil, domain.Refused(err)
	}
	var stale []string
	for _, name := range names {
		if !domain.Recorded(name) {
			continue
		}
		if record, ok := s.files.Load(name); ok && record.Task == cmd.TaskID {
			stale = append(stale, name)
		}
	}
	if err := s.remove(stale); err != nil {
		return nil, err
	}
	return &ReleaseResult{}, nil
}

// remove unlinks entries and makes the removals durable.
func (s *Service) remove(names []string) error {
	removed := false
	for _, name := range names {
		gone, err := s.files.Remove(name)
		removed = removed || gone
		if err != nil {
			return changed(err, removed)
		}
	}
	if removed {
		return domain.Doubtful(s.files.Sync())
	}
	return nil
}

type ReconcileCommand struct{ Unresolved []domain.Operation }

type ReconcileResult struct{}

// Reconcile brings the fence in line with what the context store still holds as
// possibly running. Missing records are raised before anything stale goes, so a
// raise that fails never leaves fewer records than were there.
func (s *Service) Reconcile(ctx context.Context, cmd ReconcileCommand) (*ReconcileResult, error) {
	keep := map[string]domain.Operation{}
	var order []string
	for _, operation := range cmd.Unresolved {
		name := domain.Name(operation.ID)
		if _, ok := keep[name]; !ok {
			order = append(order, name)
		}
		keep[name] = operation
	}
	names, _, err := s.files.Entries()
	if err != nil {
		return nil, domain.Refused(err)
	}
	present := map[string]bool{}
	for _, name := range names {
		present[name] = true
	}
	raised := false
	for _, name := range order {
		if present[name] {
			if record, entry := s.files.Inspect(name); entry == domain.Raised && record.Operation == keep[name] {
				continue
			}
		}
		if err := s.raise(ctx, keep[name]); err != nil {
			return nil, changed(err, raised)
		}
		raised = true
	}
	var stale []string
	for _, name := range names {
		if domain.Stale(name, keep) {
			stale = append(stale, name)
		}
	}
	if err := s.remove(stale); err != nil {
		return nil, changed(err, raised)
	}
	return &ReconcileResult{}, nil
}
