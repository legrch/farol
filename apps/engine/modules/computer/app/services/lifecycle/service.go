// Package lifecycle is the owner of the Computer MCP lifetime under one launch
// root: it prepares a launch contract, admits the processes that serve it,
// closes admission for a Stop and says when that Stop is proven.
//
// One Service is one owner. What it confirmed is known only to it: another one
// reads the same markers and answers unconfirmed.
package lifecycle

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// patience is how long a preparation or a proof waits for the members to go.
const patience = 5 * time.Second

type Service struct {
	files   repo.Lifecycle
	history capability.ShellHistory
	id      string

	// turn guards what follows: one value in it is the right to use it.
	turn        chan struct{}
	state       domain.State
	interrupted bool
	// stopped is closed by the next Stop of this owner and replaced.
	stopped chan struct{}
}

// New names this owner's lifetime, so that a proof of its Stop is told from
// another owner's.
func New(files repo.Lifecycle, history capability.ShellHistory) (*Service, error) {
	id, err := files.Identity()
	if err != nil {
		return nil, domain.Refused(err)
	}
	return &Service{files: files, history: history, id: id, turn: make(chan struct{}, 1), stopped: make(chan struct{})}, nil
}

// Revision is the order of what an owner is asked against its Stops: the
// owner's lifetime and the number of its newest Stop. Stop and Proof answer the
// current one; a preparation and a confirmation carry the one their asker
// saw last, so that neither speaks over a Stop its asker does not know of.
type Revision struct {
	Lifetime string
	Stop     int
}

// Member is one living process of a launch contract.
type Member struct {
	// turn guards the one departure.
	turn   chan struct{}
	left   bool
	marker string
	lock   repo.LifetimeLock
	err    error
}

func (s *Service) with(change func(*domain.State)) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	change(&s.state)
}

// outcome makes a failure unknown once a marker may have changed.
func outcome(err error, wrote bool) error {
	if wrote {
		return domain.Doubtful(err)
	}
	return domain.Refused(err)
}

// released reports a lock that could not be given up.
func released(err error, lock repo.LifetimeLock) error {
	if failed := lock.Release(); failed != nil {
		return domain.Doubtful(failed)
	}
	return err
}

// inactive holds that every member marker is whole. It is asked under the
// exclusive lock, which excludes every living member: what is left is history.
func (s *Service) inactive() error {
	entries, err := s.files.Entries()
	if err != nil {
		return err
	}
	members, err := domain.Members(entries)
	if err != nil {
		return err
	}
	for _, name := range members {
		there, err := s.files.Marker(name)
		if err != nil {
			return err
		}
		if !there {
			return domain.ErrMarker
		}
	}
	return nil
}

func (s *Service) settled() error {
	entries, err := s.files.Entries()
	if err != nil {
		return err
	}
	return domain.Settled(entries)
}

func (s *Service) clean() error {
	fenced, err := s.files.Fenced()
	if err != nil {
		return err
	}
	return domain.Clean(fenced)
}

// revoke ends every prepared contract. It runs with the lifetime held alone.
// wrote is set once a revocation was made.
func (s *Service) revoke(wrote *bool) error {
	entries, err := s.files.Entries()
	if err != nil {
		return err
	}
	return domain.Revocations(entries, func(prepared, revoked string) error {
		if _, err := s.files.Revocable(prepared); err != nil {
			return err
		}
		created, err := s.files.Mark(revoked)
		*wrote = *wrote || created
		return err
	})
}

// marked holds that a Stop closed admission.
func (s *Service) marked() error {
	there, err := s.files.Marker(domain.Stopping)
	if err == nil && !there {
		err = domain.ErrStop
	}
	return err
}

func (s *Service) leave(member *Member, unresolved bool) error {
	if !unresolved {
		if err := s.files.Unmark(member.marker); err != nil {
			return domain.Refused(err)
		}
	}
	if err := s.files.Sync(); err != nil {
		return domain.Doubtful(err)
	}
	return released(nil, member.lock)
}

func (s *Service) proof(state *domain.State) ProofResult {
	result := ProofResult{Revision: Revision{Lifetime: s.id, Stop: state.Stops()}}
	if confirmed, ok := state.Proof(); ok {
		result.Proof = &Proof{Lifetime: s.id, Stop: confirmed.Stop, Preparation: confirmed.Preparation}
	}
	return result
}

// proven runs a check of a standing Stop with every member excluded: the
// exclusive lock is the proof that none lives.
func (s *Service) proven(ctx context.Context, wait time.Duration, current func() error) (err error) {
	if wait <= 0 {
		wait = patience
	}
	lock, err := s.files.Lock(ctx, true, wait)
	if err != nil {
		return domain.Refused(err)
	}
	wrote := false
	defer func() { err = released(err, lock) }()
	steps := []func() error{s.settled, s.marked}
	if current != nil {
		// A confirmation also revokes, unless something newer arrived during
		// the wait.
		steps = append(steps, current, func() error { return s.revoke(&wrote) })
	}
	for _, step := range append(steps, s.inactive, s.clean) {
		if err := step(); err != nil {
			return outcome(err, wrote)
		}
	}
	return nil
}

// Proof names the owner's lifetime and the Stop and preparation it proved.
type Proof struct {
	Lifetime          string
	Stop, Preparation int
}
