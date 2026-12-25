package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

type AdmitCommand struct{}

type AdmitResult struct{ Change }

// Admit adds the task the owner asks for under the lease, with identities made
// here.
func (s *Service) Admit(ctx context.Context, _ AdmitCommand) (*AdmitResult, error) {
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
		id = ids[0]
		return r.AdmitOwner(id, ids[1], ids[2])
	}})
	if err != nil {
		return nil, err
	}
	return &AdmitResult{changed(next, id)}, nil
}

// A command about a task names it by its identity and by TurnID, which its
// admission answered with.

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
