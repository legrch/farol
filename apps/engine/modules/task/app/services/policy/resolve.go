package policy

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

type ResolveQuery struct {
	Config    []byte
	Selection []byte
}

type ResolveResult policy.Resolution

func (s *Service) Resolve(ctx context.Context, q ResolveQuery) (*ResolveResult, error) {
	if s == nil || s.policy == nil {
		return &ResolveResult{Status: policy.Unavailable}, nil
	}
	result, err := s.policy.Resolve(ctx, capabilityport.ResolveParams{
		Config:    q.Config,
		Selection: q.Selection,
	})
	if err != nil {
		return nil, err
	}
	return (*ResolveResult)(&result), nil
}
