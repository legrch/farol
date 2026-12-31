//go:build darwin || linux

package lifecycle

import (
	"errors"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// The lifetime is the process's: nothing the program drops may give it up.
func TestADroppedMemberKeepsTheLifetimeUntilItsProcessEnds(t *testing.T) {
	for name, environment := range map[string][]string{
		"dropped":              nil,
		"after a failed leave": {"LIFETIME_MEMBER_LEAVE=fail"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, root := fixture(t)
			if err := prepare(s, a); err != nil {
				t.Fatal(err)
			}
			kill := process(t, root, environment...)
			stop(t, s)
			if err := s.WaitForStop(within(t, time.Millisecond)); !errors.Is(err, domain.ErrMember) {
				t.Fatal("a living process lost its lifetime", err)
			}
			kill()
			if err := s.WaitForStop(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
