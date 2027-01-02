package policy

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

func TestResolveWithoutPolicy(t *testing.T) {
	var s *Service
	got, err := s.ResolvePolicy(context.Background(), ResolvePolicyQuery{})
	if err != nil || got.Status != policy.Unavailable {
		t.Fatal(got, err)
	}
}
