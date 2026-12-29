//go:build darwin || linux

package lifecycle

import (
	"errors"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	markers "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
)

// faults is the real repo with failures and interruptions at chosen steps.
type faults struct {
	*markers.Repo
	sync, unmark, release error
	// Each runs once: before a mark, and before the lock is given up.
	marking, releasing func(name string)
	// Each runs once: before the exclusive lock is asked for, after a lock was
	// given up, as the fenced work is read, and after a marker was read.
	locking, unlocked, fenced, marked func()
}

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
		_, first := s.Leave(ctx, LeaveCommand{Member: member})
		repo.unmark, repo.sync = nil, nil
		_, second := s.Leave(ctx, LeaveCommand{Member: member})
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
			if _, err := s.Drop(ctx, DropCommand{Member: member}); err != nil {
				t.Fatal(name, err)
			}
		}
		if _, err := s.Wait(ctx, WaitCommand{}); err != nil {
			t.Fatal(name, "an ended member kept the lifetime", err)
		}
		if _, third := s.Leave(ctx, LeaveCommand{Member: member}); third != first {
			t.Fatal(name, third)
		}
	}
}
