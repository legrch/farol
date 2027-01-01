package policy

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

func TestResolveWithoutPolicy(t *testing.T) {
	for _, s := range []*Service{nil, New(Deps{})} {
		got, err := s.Resolve(context.Background(), ResolveQuery{})
		if err != nil || got.Status != policy.Unavailable {
			t.Fatal(got, err)
		}
	}
}
