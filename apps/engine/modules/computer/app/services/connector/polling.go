package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ObservePollingQuery carries numeric helper reports only, never credentials,
// raw labels, URLs or an authority/attachment claim. Nil means unobserved.
type ObservePollingQuery struct {
	Cycles, Errors, LastSuccessMillis *uint64
}

// ObservePollingResult is a detached diagnostic observation. Recent means the
// helper reports a recent poll, never an external call or permission to retry.
type ObservePollingResult struct {
	State                      check.PollingState
	ObservedAtMillis           uint64
	Cycles, Errors, AgeSeconds *uint64
}

func pollingCopy(value *uint64) *uint64 {
	if value == nil {
		return nil
	}
	v := *value
	return &v
}

func (s *Service) ObservePolling(ctx context.Context, query ObservePollingQuery) (*ObservePollingResult, error) {
	if ctx == nil {
		return nil, failure()
	}
	const maximum = uint64(9007199254740991)
	for _, value := range []*uint64{query.Cycles, query.Errors, query.LastSuccessMillis} {
		if value != nil && *value > maximum {
			return nil, failure()
		}
	}
	var result *ObservePollingResult
	err := s.withCurrent(ctx, func(binding *authority.Binding) error {
		if binding == nil {
			return failure()
		}
		now := s.clock.Now().UnixMilli()
		if ctx.Err() != nil || now <= 0 || uint64(now) > maximum {
			return failure()
		}
		state, age := check.JudgePolling(query.LastSuccessMillis, uint64(now))
		result = &ObservePollingResult{State: state, ObservedAtMillis: uint64(now), Cycles: pollingCopy(query.Cycles), Errors: pollingCopy(query.Errors), AgeSeconds: age}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
