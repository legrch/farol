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

// Revision is the order of what an owner is asked against its Stops: the
// owner's lifetime and the number of its newest Stop. Stop and Proof answer the
// current one; a preparation and a confirmation carry the one their asker
// saw last, so that neither speaks over a Stop its asker does not know of.
type Revision struct {
	Lifetime string
	Stop     int
}

type PrepareCommand struct {
	Digest string
	Seen   Revision
}

type PrepareResult struct{}

// Prepare admits the members of one new launch contract and revokes every other
// one. One asked under an older revision is refused. A Stop that arrives while
// it runs wins: admission stays closed and this contract is never admitted.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	if !domain.Digest(cmd.Digest) {
		return nil, domain.ErrDigest
	}
	err := error(domain.ErrStopped)
	if cmd.Seen.Lifetime == s.id {
		s.with(func(state *domain.State) { err = state.Prepare(cmd.Seen.Stop) })
	}
	if err != nil {
		return nil, err
	}
	superseded := func() (stopped bool) {
		s.with(func(state *domain.State) { stopped = state.Superseded(cmd.Seen.Stop) })
		return stopped
	}
	lock, err := s.files.Lock(ctx, true, patience)
	if err != nil {
		return nil, domain.Refused(err)
	}
	wrote := false
	if err = s.prepare(cmd.Digest, superseded, &wrote); err != nil {
		err = outcome(err, wrote)
	}
	if err = released(err, lock); err != nil {
		return nil, err
	}
	return &PrepareResult{}, nil
}

// prepare runs with the lifetime held alone. A preparation that a Stop overtook
// before it wrote anything writes nothing: a newer one may be waiting its turn.
// One overtaken while it wrote takes back what it published.
func (s *Service) prepare(digest string, superseded func() bool, wrote *bool) error {
	if superseded() {
		return domain.ErrStopped
	}
	for _, step := range []func() error{s.settled, s.inactive, s.clean} {
		if err := step(); err != nil {
			return err
		}
	}
	if superseded() {
		return domain.ErrStopped
	}
	err := s.publish(digest, wrote)
	if !superseded() {
		return err
	}
	// Still alone: close admission and revoke, including what was just
	// published.
	created, failed := s.files.Mark(domain.Stopping)
	*wrote = *wrote || created
	if failed == nil {
		failed = s.revoke(wrote)
	}
	if failed != nil {
		return failed
	}
	return domain.ErrStopped
}

func (s *Service) publish(digest string, wrote *bool) error {
	s.with((*domain.State).Publish)
	if err := s.revoke(wrote); err != nil {
		return err
	}
	created, err := s.files.Mark(domain.Prepared(digest))
	*wrote = *wrote || created
	if err != nil {
		return err
	}
	revoked, err := s.files.Marker(domain.Revoked(digest))
	if err != nil {
		return err
	}
	if revoked {
		return domain.ErrReused
	}
	stopping, err := s.files.Marker(domain.Stopping)
	if err != nil {
		return err
	}
	if stopping {
		if err := s.files.Resume(); err != nil {
			return err
		}
		*wrote = true
	}
	return s.files.Sync()
}

type JoinCommand struct{ Digest string }

type JoinResult struct{ Member *Member }

// Member is one living process of a launch contract.
type Member struct {
	// turn guards the one departure.
	turn   chan struct{}
	left   bool
	marker string
	lock   repo.LifetimeLock
	err    error
}

// Join admits one process that serves a prepared contract, before it serves
// anything. It holds the shared lifetime until it leaves or dies.
func (s *Service) Join(ctx context.Context, cmd JoinCommand) (*JoinResult, error) {
	if !domain.Digest(cmd.Digest) {
		return nil, domain.ErrDigest
	}
	lock, err := s.files.Lock(ctx, false, 0)
	if err != nil {
		return nil, domain.Refused(err)
	}
	marker, wrote, err := s.join(cmd.Digest)
	if err != nil {
		return nil, released(outcome(err, wrote), lock)
	}
	return &JoinResult{Member: &Member{turn: make(chan struct{}, 1), marker: marker, lock: lock}}, nil
}

func (s *Service) join(digest string) (string, bool, error) {
	prepared, err := s.files.Marker(domain.Prepared(digest))
	if err != nil {
		return "", false, err
	}
	if !prepared {
		return "", false, domain.ErrPrepared
	}
	for _, name := range []string{domain.Stopping, domain.Revoked(digest)} {
		closed, err := s.files.Marker(name)
		if err != nil {
			return "", false, err
		}
		if closed {
			return "", false, domain.ErrRevoked
		}
	}
	id, err := s.files.Identity()
	if err != nil {
		return "", false, err
	}
	marker := domain.Instance(id)
	created, err := s.files.Mark(marker)
	return marker, created, err
}

type LeaveCommand struct {
	Member *Member
	// EffectsUnresolved keeps the member's marker as history.
	EffectsUnresolved bool
}

type LeaveResult struct{}

// Leave ends a member once; a second call answers as the first did. A departure
// that cannot be recorded keeps the lifetime held, so that no Stop is proven
// until the member's connection ends.
func (s *Service) Leave(_ context.Context, cmd LeaveCommand) (*LeaveResult, error) {
	member := cmd.Member
	member.turn <- struct{}{}
	defer func() { <-member.turn }()
	if !member.left {
		member.left, member.err = true, s.leave(member, cmd.EffectsUnresolved)
	}
	if member.err != nil {
		return nil, member.err
	}
	return &LeaveResult{}, nil
}

type DropCommand struct{ Member *Member }

type DropResult struct{}

// Drop is a member whose connection ended with every call of it returned. One
// that did not leave leaves its marker as history. It runs nothing any more, so
// its hold on the lifetime goes whatever could or could not be recorded.
func (s *Service) Drop(_ context.Context, cmd DropCommand) (*DropResult, error) {
	member := cmd.Member
	member.turn <- struct{}{}
	defer func() { <-member.turn }()
	if !member.left {
		member.left, member.err = true, s.leave(member, true)
	}
	if err := released(nil, member.lock); err != nil {
		return nil, err
	}
	return &DropResult{}, nil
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
