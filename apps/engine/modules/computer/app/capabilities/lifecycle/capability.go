// Package lifecycle is the owner of the Computer MCP lifetime under one launch
// root: it prepares a launch contract, admits the processes that serve it,
// closes admission for a Stop and says when that Stop is proven.
//
// One Capability is one owner. What it confirmed is known only to it: another one
// reads the same markers and answers unconfirmed.
package lifecycle

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// patience is how long a preparation or a proof waits for the members to go.
const patience = 5 * time.Second

type Capability struct {
	files   repoport.Lifecycle
	history capabilityport.ShellHistory
	id      string

	// turn guards what follows: one value in it is the right to use it.
	turn        chan struct{}
	state       lifecycle.State
	interrupted bool
	// stopped is closed by the next Stop of this owner and replaced.
	stopped chan struct{}
}

var (
	_ capabilityport.StartLifecycle     = (*Capability)(nil)
	_ capabilityport.ExecutionLifecycle = (*Capability)(nil)
	_ capabilityport.LaunchRoot         = (*Capability)(nil)
)

// New names this owner's lifetime, so that a proof of its Stop is told from
// another owner's.
func New(files repoport.Lifecycle, history capabilityport.ShellHistory) (*Capability, error) {
	id, err := files.NewIdentity()
	if err != nil {
		return nil, lifecycle.Refused(err)
	}
	return &Capability{
		files:   files,
		history: history,
		id:      id,
		turn:    make(chan struct{}, 1),
		stopped: make(chan struct{}),
	}, nil
}

// member is one living process of a launch contract.
type member struct {
	// turn guards the one departure.
	turn   chan struct{}
	left   bool
	marker string
	lock   repoport.LifetimeLock
	err    error
}

func (s *Capability) with(change func(*lifecycle.State)) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	change(&s.state)
}

// outcome makes a failure unknown once a marker may have changed.
func outcome(err error, wrote bool) error {
	if wrote {
		return lifecycle.Doubtful(err)
	}
	return lifecycle.Refused(err)
}

// released reports a lock that could not be given up.
func released(err error, lock repoport.LifetimeLock) error {
	if failed := lock.Release(); failed != nil {
		return lifecycle.Doubtful(failed)
	}
	return err
}

// inactive holds that every member marker is whole. It is asked under the
// exclusive lock, which excludes every living member: what is left is history.
func (s *Capability) inactive() error {
	entries, err := s.files.ListMarkers()
	if err != nil {
		return err
	}
	members, err := lifecycle.Members(entries)
	if err != nil {
		return err
	}
	for _, name := range members {
		there, err := s.files.HasMarker(name)
		if err != nil {
			return err
		}
		if !there {
			return domain.ErrLifecycleMarker
		}
	}
	return nil
}

func (s *Capability) settled() error {
	entries, err := s.files.ListMarkers()
	if err != nil {
		return err
	}
	return lifecycle.Settled(entries)
}

func (s *Capability) clean() error {
	fenced, err := s.files.ListFences()
	if err != nil {
		return err
	}
	return lifecycle.Clean(fenced)
}

// revoke ends every prepared contract. It runs with the lifetime held alone.
// wrote is set once a revocation was made.
func (s *Capability) revoke(wrote *bool) error {
	entries, err := s.files.ListMarkers()
	if err != nil {
		return err
	}
	return lifecycle.Revocations(entries, func(prepared, revoked string) error {
		if _, err := s.files.HasRevocableMarker(prepared); err != nil {
			return err
		}
		created, err := s.files.CreateMarker(revoked)
		*wrote = *wrote || created
		return err
	})
}

// marked holds that a Stop closed admission.
func (s *Capability) marked() error {
	there, err := s.files.HasMarker(lifecycle.Stopping)
	if err == nil && !there {
		err = domain.ErrLifecycleStop
	}
	return err
}

func (s *Capability) leave(member *member, unresolved bool) error {
	if !unresolved {
		if err := s.files.DeleteMarker(member.marker); err != nil {
			return lifecycle.Refused(err)
		}
	}
	if err := s.files.SyncDirectory(); err != nil {
		return lifecycle.Doubtful(err)
	}
	return released(nil, member.lock)
}

// proof is the revision of this owner and the acknowledgement of its newest
// Stop if it has one.
func (s *Capability) proof(state *lifecycle.State) capabilityport.LaunchState {
	result := capabilityport.LaunchState{Revision: connector.StartRevision{
		Lifetime: s.id,
		Stop:     state.Stops(),
	}}
	if confirmed, ok := state.Proof(); ok {
		result.Proof = &capabilityport.ProvenStop{
			Lifetime:    s.id,
			Stop:        confirmed.Stop,
			Preparation: confirmed.Preparation,
		}
	}
	return result
}

// proven runs a check of a standing Stop with every member excluded: the
// exclusive lock is the proof that none lives.
func (s *Capability) proven(ctx context.Context, wait time.Duration, current func() error) (err error) {
	if wait <= 0 {
		wait = patience
	}
	lock, err := s.files.LockLifetime(ctx, repoport.LockLifetimeParams{
		Exclusive: true,
		Wait:      wait,
	})
	if err != nil {
		return lifecycle.Refused(err)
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
