// Package access keeps the owner approval and the participants of one profile in
// its private directory. OpenMode opens that store and Create provisions one.
package access

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

// Repo is the profile's sole current Computer authority owner. The trusted
// assembler supplies its private directory and binding; no workspace request
// selects either. All approval/grant changes must use this owner before product
// activation. Independent TS settings writers are not serialized by this lock.
// One native lock is held for the backend lifetime; Close belongs to its owner.
type Repo struct {
	mutex            sync.Mutex
	binding          Binding
	disk             *disk.Disk
	clock            clock.Clock
	current          document.State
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
	poisoned         bool
	closed           bool

	// earlier names the participants that were already saved when this store
	// opened: an earlier holder of its lock admitted them, and that holder ended.
	earlier map[string]bool
	// removed names the participants this holder removed to make room.
	removed map[string]bool
}

var _ repoport.AccessRepository = (*Repo)(nil)

// The two types of the packages below that code outside this folder names.
type Binding = document.Binding
type CommitFailure = fault.CommitFailure

type Status struct {
	Revision        uint64
	Generation      uint64
	ApprovalPresent bool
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
	if !document.ValidBinding(b) || now == nil {
		return nil, fault.Unavailable()
	}
	return openWithDisk(root, b, now, create, func(root string) (*disk.Disk, error) {
		return disk.Open(ctx, root, disk.Native())
	})
}

// Only package tests inject native receipt failures into the real disk adapter.
// Production callers cannot select a weaker restore path.
func openWithDisk(root string, b Binding, now clock.Clock, create bool, openDisk func(string) (*disk.Disk, error)) (*Repo, error) {
	if !document.ValidBinding(b) || now == nil {
		return nil, fault.Unavailable()
	}
	d, err := openDisk(root)
	if err != nil {
		return nil, err
	}
	s := &Repo{
		binding: b,
		disk:    d,
		clock:   now,
	}
	fail := func(primary error) (*Repo, error) {
		return nil, fault.Refuse(primary, d.Close())
	}
	if create {
		initial := document.State{Participants: map[string]document.RetainedParticipant{}}
		raw, err := document.EncodeState(b, initial)
		if err != nil {
			return fail(err)
		}
		if err = d.Create(raw); err != nil {
			return fail(err)
		}
	}
	raw, err := d.Read()
	if err != nil {
		return fail(err)
	}
	if s.current, err = document.DecodeState(b, raw); err != nil {
		return fail(err)
	}
	s.earlier, s.removed = map[string]bool{}, map[string]bool{}
	for id := range s.current.Participants {
		s.earlier[id] = true
	}
	// An unknown publication cannot lose its fence merely because visible bytes
	// can be decoded. Restore must qualify those exact bytes before activation.
	if err = d.Confirm(raw); err != nil {
		return fail(err)
	}
	s.digest = disk.Digest(raw)
	if err = s.restoreJournal(); err != nil {
		return fail(err)
	}
	if err = s.restoreStopLedger(); err != nil {
		return fail(err)
	}
	d.Sweep()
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
			return fault.Refuse(domain.ErrStopPending)
		}
		return fault.Unavailable()
	}
	return nil
}

func (s *Repo) Close() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.closed = true
	// No original effect admission survives lifetime retirement.
	s.activeStopID = ""
	return s.disk.Close()
}
func (s *Repo) next(ctx context.Context, revision uint64) (document.State, error) {
	if err := s.check(ctx); err != nil {
		return document.State{}, err
	}
	return s.nextState(revision)
}
func (s *Repo) nextState(revision uint64) (document.State, error) {
	if revision != s.current.Revision || revision == ^uint64(0) {
		return document.State{}, fault.Unavailable()
	}
	n := s.current
	n.Revision++
	n.Participants = make(map[string]document.RetainedParticipant, len(s.current.Participants))
	for id, p := range s.current.Participants {
		n.Participants[id] = document.RetainedParticipant{
			Value:   document.CopyParticipant(p.Value),
			Revoked: p.Revoked,
		}
	}
	if n.Approval != nil {
		a := document.CopyApproval(*n.Approval)
		n.Approval = &a
	}
	return n, nil
}
func (s *Repo) commit(ctx context.Context, n document.State) error {
	return s.commitWithPublication(ctx, n, nil)
}

func (s *Repo) commitWithPublication(ctx context.Context, n document.State, withPublication func(func() error) error) error {
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	raw, err := document.EncodeNextState(s.binding, s.current, n)
	if err != nil {
		return err
	}
	// The same decoder gates restore and ingress, including graph and bounds.
	if _, err = document.DecodeState(s.binding, raw); err != nil {
		return err
	}
	if err = s.disk.WriteWithPublication(raw, s.digest, withPublication); err != nil {
		// Only the sole pre-publication refusal is known clean. A later cleanup
		// failure may wrap that refusal and must still poison this owner.
		if _, refused := err.(*fault.PublicationRefusal); !refused {
			s.poisoned = true
		}
		return err
	}
	s.current = n
	s.digest = disk.Digest(raw)
	return nil
}
