package registry

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// Origin says who asks for a new task.
type Origin string

const (
	// FromOwner is the owner's "New task".
	FromOwner Origin = "owner"
	// FromThread is a Codex host thread's first turn.
	FromThread Origin = "thread"
)

type AdmitCommand struct {
	Origin Origin
	// Thread is the host thread's identity and Epoch the page-turn epoch of the
	// turn its admission starts; both are read only for FromThread.
	Thread string
	Epoch  uint64
}

type AdmitResult struct{ Change }

// Admit adds a task under the lease, with identities made here. A thread's
// admission is also the start of its turn, which Launch can then put in flight.
func (s *Service) Admit(ctx context.Context, cmd AdmitCommand) (*AdmitResult, error) {
	var id string
	next, err := s.apply(ctx, change{leased: true, transition: func(r registry.Registry) (registry.Registry, error) {
		var ids [3]string
		for i := range ids {
			made, err := s.parts.IDs.New()
			if err != nil {
				return r, ErrUnavailable
			}
			ids[i] = made
		}
		switch cmd.Origin {
		case FromOwner:
			id = ids[0]
			return r.AdmitOwner(id, ids[1], ids[2])
		case FromThread:
			id = cmd.Thread
			next, err := r.AdmitThread(id, ids[2])
			switch {
			case errors.Is(err, registry.ErrValue):
				return r, ErrIdentity
			case err != nil:
				return r, err
			}
			return next.Open(id, cmd.Epoch)
		}
		return r, registry.ErrValue
	}})
	if err != nil {
		return nil, err
	}
	return &AdmitResult{changed(next, id)}, nil
}

// A command about a task names it by its identity and by TurnID, which its
// admission answered with. The identity alone does not: a thread's task can be
// closed and admitted again, with a page whose epochs start over.

// admission refuses a command about an admission that is not the live one.
func admission(r registry.Registry, id, turnID string) error {
	task, found := r.Task(id)
	switch {
	case !found:
		return registry.ErrMissing
	case task.TurnID != turnID:
		return registry.ErrStale
	}
	return nil
}

// of makes a transition of one admission only.
func of(id, turnID string, next func(registry.Registry) (registry.Registry, error)) func(registry.Registry) (registry.Registry, error) {
	return func(r registry.Registry) (registry.Registry, error) {
		if err := admission(r, id, turnID); err != nil {
			return r, err
		}
		return next(r)
	}
}
