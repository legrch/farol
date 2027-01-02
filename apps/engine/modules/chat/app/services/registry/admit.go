package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

type AdmitCommand struct{}

type AdmitResult struct {
	Change
}

// Admit adds the task the owner asks for under the lease, with identities made
// here.
func (s *Service) Admit(ctx context.Context, _ AdmitCommand) (*AdmitResult, error) {
	var id string
	next, err := s.apply(ctx, change{
		leased: true,
		transition: func(r conversation.Registry) (conversation.Registry, error) {
			if !s.ready(ctx) {
				return r, domain.ErrUnverified
			}
			var ids [3]string
			for i := range ids {
				made, err := s.parts.IDs.NewID()
				if err != nil {
					return r, ErrUnavailable
				}
				ids[i] = made
			}
			id = ids[0]
			return r.AdmitOwner(id, ids[1], ids[2])
		},
	})
	if err != nil {
		return nil, err
	}
	return &AdmitResult{changed(next, id)}, nil
}
