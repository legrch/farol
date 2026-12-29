package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ResolveQuery struct{ Selection task.Selection }

type ResolveResult struct {
	Binding      task.Binding
	Capabilities task.Capabilities
}

func (s *Service) Resolve(ctx context.Context, req ResolveQuery) (*ResolveResult, error) {
	binding, err := s.authority.Resolve(ctx, req.Selection)
	if err != nil {
		return nil, err
	}
	if !binding.Valid() || !binding.Matches(req.Selection) {
		return nil, task.ErrIdentity
	}
	provider := s.providers[binding.Provider]
	if provider == nil {
		return nil, task.ErrUnavailable
	}
	caps, err := provider.Supports(ctx, binding)
	if err != nil {
		return nil, err
	}
	if err := s.recheck(ctx, binding); err != nil {
		return nil, err
	}
	return &ResolveResult{binding, caps}, nil
}
