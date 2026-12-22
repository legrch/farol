package registry

import (
	"context"

	"github.com/legrch/farol/modules/task/domain/registry"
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
	// Thread is the host thread's identity, read only for FromThread.
	Thread string
}

type AdmitResult struct{ Change }

// Admit adds a task under the lease, with identities made here.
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
			return r.AdmitThread(id, ids[2])
		}
		return r, registry.ErrValue
	}})
	if err != nil {
		return nil, err
	}
	return &AdmitResult{changed(next, id)}, nil
}
