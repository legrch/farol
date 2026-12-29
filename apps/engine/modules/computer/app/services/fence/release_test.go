//go:build darwin || linux

package fence

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestRemovalsThatPartlyHappenedAreUnknown(t *testing.T) {
	for _, run := range []func(*Service) error{
		func(s *Service) error { _, err := s.Release(ctx, ReleaseCommand{TaskID: "t"}); return err },
		func(s *Service) error { _, err := s.Reconcile(ctx, ReconcileCommand{}); return err },
	} {
		for removals, kind := range map[int]failure.Kind{0: failure.Refused, 1: failure.Unknown} {
			s, repo, _ := fixture(t)
			if err := errors.Join(raise(s, "1", "t"), raise(s, "2", "t")); err != nil {
				t.Fatal(err)
			}
			repo.removals = removals
			if err := run(s); failure.Of(err) != kind {
				t.Fatal(removals, err)
			}
		}
	}
}
