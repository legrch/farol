package policy

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

type ResolvePolicyQuery struct {
	Config    []byte
	Selection []byte
}

type ResolvePolicyResult policy.Resolution

func (s *Service) ResolvePolicy(ctx context.Context, q ResolvePolicyQuery) (*ResolvePolicyResult, error) {
	if s == nil || s.policy == nil {
		return &ResolvePolicyResult{Status: policy.Unavailable}, nil
	}
	result, err := s.policy.Resolve(ctx, capabilityport.ResolveParams{
		Config:    q.Config,
		Selection: q.Selection,
	})
	if err != nil {
		return nil, err
	}
	return (*ResolvePolicyResult)(&result), nil
}
