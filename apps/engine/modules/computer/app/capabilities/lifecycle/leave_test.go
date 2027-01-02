//go:build darwin || linux

package lifecycle

import (
	"errors"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestAMemberLeavesOnceAndKeepsTheLifetimeWhenItsDepartureIsNotRecorded(t *testing.T) {
	for name, fail := range map[string]func(*faults){
		"marker stays": func(f *faults) { f.unmark = errDisk },
		"not durable":  func(f *faults) { f.sync = errDisk },
	} {
		s, repo, _ := fixture(t)
		if err := prepare(s, a); err != nil {
			t.Fatal(err)
		}
		member := join(t, s, a)
		fail(repo)
		first := s.Leave(ctx, capabilityport.LeaveParams{
			Member:            member,
			EffectsUnresolved: false,
		})
		repo.unmark, repo.sync = nil, nil
		second := s.Leave(ctx, capabilityport.LeaveParams{
			Member:            member,
			EffectsUnresolved: false,
		})
		if !errors.Is(first, errDisk) || second != first {
			t.Fatal(name, first, second)
		}
		stop(t, s)
		if err := s.WaitForStop(within(t, time.Millisecond)); !errors.Is(err, domain.ErrLifecycleMember) {
			t.Fatal(name, "the lifetime was given up", err)
		}
		// Its connection ending gives it up, and the departure still answers as
		// it did.
		for range 2 {
			if err := s.Drop(ctx, member); err != nil {
				t.Fatal(name, err)
			}
		}
		if err := s.WaitForStop(ctx); err != nil {
			t.Fatal(name, "an ended member kept the lifetime", err)
		}
		if third := s.Leave(ctx, capabilityport.LeaveParams{
			Member:            member,
			EffectsUnresolved: false,
		}); third != first {
			t.Fatal(name, third)
		}
	}
}
