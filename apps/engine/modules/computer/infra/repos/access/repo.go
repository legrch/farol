// Package access keeps the owner approval and the participants of one profile in
// its private directory. OpenMode opens that store and Create provisions one.
package access

import (
	"context"
	"errors"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Repo is the profile's sole current Computer authority owner. The trusted
// assembler supplies its private directory and binding; no workspace request
// selects either. All approval/grant changes must use this owner before product
// activation. Independent TS settings writers are not serialized by this lock.
// One native lock is held for the backend lifetime; Close belongs to its owner.
type Repo struct {
	mutex            sync.Mutex
	binding          Binding
	disk             *disk
	clock            clock.Clock
	current          state
	digest           [32]byte
	journal          journal.Journal
	journalPresent   bool
	journalDigest    [32]byte
	stops            journal.StopLedger
	stopPresent      bool
	stopLedgerDigest [32]byte
	activeStopID     string // only a fresh confirmed first BeginStop can set it; never restored
	stopWithdrawn    bool   // one original connector withdrawal attempt; never restored
	inheritedStopID  string // the entry that was unfinished when this store opened
	poisoned, closed bool

	// earlier names the participants that were already saved when this store
	// opened: an earlier holder of its lock admitted them, and that holder ended.
	earlier map[string]bool
	// removed names the participants this holder removed to make room.
	removed map[string]bool
}

var _ repo.AccessRepository = (*Repo)(nil)

// CommitFailure preserves the distinction between an unavailable owner and a
// possibly published authority update. Its Error text uses the existing safe
// refusal vocabulary; Is/As retain causes, which must not be logged. It never
// authorizes automatic replay.
type CommitFailure struct {
	Unknown bool
	cause   error
}

func (e *CommitFailure) Error() string {
	return unavailable().Error()
}

func (e *CommitFailure) Unwrap() error {
	return errors.Join(unavailable(), e.cause)
}

// Kind is Unknown for a possibly published update, so it is never reported as a
// refusal, and Refused otherwise to keep the wire status refused with
// COMPUTER_AUTHORITY_STORE_UNAVAILABLE; changing that to Unavailable is a
// separate error-migration decision.
func (e *CommitFailure) Kind() kernel.Kind {
	if e == nil || e.Unknown {
		return kernel.Unknown
	}
	return kernel.Refused
}
func OutcomeUnknown(err error) bool {
	var failure *CommitFailure
	return errors.As(err, &failure) && failure.Unknown
}

type Status struct {
	Revision, Generation uint64
	ApprovalPresent      bool
}

// Create starts with no approval and no participants. It cannot replace an
// existing snapshot.
func Create(root string, binding Binding, now clock.Clock) (*Repo, error) {
	return open(context.Background(), root, binding, now, true)
}

// OpenMode selects by the trusted launcher's store mode: "create" provisions
// the first snapshot and every other mode opens the existing one. Neither falls
// back to the other. Opening restores exactly the protected current state, never
// an expired launch snapshot or a fabricated default approval. A predecessor
// that still holds the store is waited for as ctx says.
func OpenMode(ctx context.Context, mode, root string, binding Binding, now clock.Clock) (*Repo, error) {
	return open(ctx, root, binding, now, mode == "create")
}

func open(ctx context.Context, root string, b Binding, now clock.Clock, create bool) (*Repo, error) {
	if !validBinding(b) || now == nil {
		return nil, unavailable()
	}
	return openWithDisk(root, b, now, create, func(root string) (*disk, error) {
		return openDiskWithin(ctx, root, nativeCleanup{})
	})
}

// Only package tests inject native receipt failures into the real disk adapter.
// Production callers cannot select a weaker restore path.
func openWithDisk(root string, b Binding, now clock.Clock, create bool, openDisk func(string) (*disk, error)) (*Repo, error) {
	if !validBinding(b) || now == nil {
		return nil, unavailable()
	}
	d, err := openDisk(root)
	if err != nil {
		return nil, err
	}
	s := &Repo{binding: b, disk: d, clock: now}
	fail := func(primary error) (*Repo, error) {
		return nil, refuse(primary, d.close())
	}
	if create {
		initial := state{Participants: map[string]retainedParticipant{}}
		raw, err := encodeState(b, initial)
		if err != nil {
			return fail(err)
		}
		if err = d.create(raw); err != nil {
			return fail(err)
		}
	}
	raw, err := d.read()
	if err != nil {
		return fail(err)
	}
	if s.current, err = decodeState(b, raw); err != nil {
		return fail(err)
	}
	s.earlier, s.removed = map[string]bool{}, map[string]bool{}
	for id := range s.current.Participants {
		s.earlier[id] = true
	}
	// An unknown publication cannot lose its fence merely because visible bytes
	// can be decoded. Restore must qualify those exact bytes before activation.
	if err = d.confirm(raw); err != nil {
		return fail(err)
	}
	s.digest = digest(raw)
	if err = s.restoreJournal(); err != nil {
		return fail(err)
	}
	if err = s.restoreStopLedger(); err != nil {
		return fail(err)
	}
	d.sweep()
	return s, nil
}
func (s *Repo) check(ctx context.Context) error {
	if err := s.checkStorage(ctx); err != nil {
		return err
	}
	// A pending or unknown continuity transition fences every current grant,
	// including a previously published store snapshot, not only the Chat route.
	if s.transitionRestricted() {
		// The refusal names a pending original Stop, so that who was refused
		// need not ask afterwards, when the Stop may be over.
		if s.stopPresent && s.stops.Pending() {
			return refuse(domain.ErrStopPending)
		}
		return unavailable()
	}
	return nil
}
func (s *Repo) Status(ctx context.Context) (Status, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.check(ctx); err != nil {
		return Status{}, err
	}
	return Status{s.current.Revision, s.current.Generation, s.current.Approval != nil}, nil
}

// Approved says whether this Store ever held an approval. A revocation keeps
// the answer, and so does a pending continuity transition, which fences grants
// and not this history.
func (s *Repo) Approved(ctx context.Context) (bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return false, err
	}
	return s.current.SeenApproval, nil
}
func (s *Repo) WithSnapshot(ctx context.Context, id string, inspect func(authority.Snapshot) error) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.check(ctx); err != nil {
		return err
	}
	if inspect == nil {
		return unavailable()
	}
	snapshot := authority.Snapshot{}
	if current, ok := s.current.Participants[id]; ok && !current.Revoked {
		p := participant(current.Value)
		snapshot.Participant = &p
		if s.current.Approval != nil {
			a := approval(*s.current.Approval)
			snapshot.Approval = &a
		}
	}
	return inspect(snapshot)
}
func (s *Repo) Close() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.closed = true
	// No original effect admission survives lifetime retirement.
	s.activeStopID = ""
	return s.disk.close()
}
func (s *Repo) next(ctx context.Context, revision uint64) (state, error) {
	if err := s.check(ctx); err != nil {
		return state{}, err
	}
	return s.nextState(revision)
}
func (s *Repo) nextState(revision uint64) (state, error) {
	if revision != s.current.Revision || revision == ^uint64(0) {
		return state{}, unavailable()
	}
	n := s.current
	n.Revision++
	n.Participants = make(map[string]retainedParticipant, len(s.current.Participants))
	for id, p := range s.current.Participants {
		n.Participants[id] = retainedParticipant{participant(p.Value), p.Revoked}
	}
	if n.Approval != nil {
		a := approval(*n.Approval)
		n.Approval = &a
	}
	return n, nil
}
func (s *Repo) commit(ctx context.Context, n state) error {
	return s.commitWithPublication(ctx, n, nil)
}

func (s *Repo) commitWithPublication(ctx context.Context, n state, withPublication func(func() error) error) error {
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	raw, err := encodeNextState(s.binding, s.current, n)
	if err != nil {
		return err
	}
	// The same decoder gates restore and ingress, including graph and bounds.
	if _, err = decodeState(s.binding, raw); err != nil {
		return err
	}
	if err = s.disk.writeWithPublication(raw, s.digest, withPublication); err != nil {
		// Only the sole pre-publication refusal is known clean. A later cleanup
		// failure may wrap that refusal and must still poison this owner.
		if _, refused := err.(*publicationRefusal); !refused {
			s.poisoned = true
		}
		return err
	}
	s.current = n
	s.digest = digest(raw)
	return nil
}
