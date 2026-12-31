//go:build darwin || linux

package lifecycle

import (
	"errors"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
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
		_, first := forMember(s, member).Leave(ctx, LeaveCommand{})
		repo.unmark, repo.sync = nil, nil
		_, second := forMember(s, member).Leave(ctx, LeaveCommand{})
		if !errors.Is(first, errDisk) || second != first {
			t.Fatal(name, first, second)
		}
		stop(t, s)
		if _, err := s.Wait(ctx, WaitCommand{Patience: time.Millisecond}); !errors.Is(err, domain.ErrMember) {
			t.Fatal(name, "the lifetime was given up", err)
		}
		// Its connection ending gives it up, and the departure still answers as
		// it did.
		for range 2 {
			if _, err := forMember(s, member).Drop(ctx, DropCommand{}); err != nil {
				t.Fatal(name, err)
			}
		}
		if _, err := s.Wait(ctx, WaitCommand{}); err != nil {
			t.Fatal(name, "an ended member kept the lifetime", err)
		}
		if _, third := forMember(s, member).Leave(ctx, LeaveCommand{}); third != first {
			t.Fatal(name, third)
		}
	}
}
