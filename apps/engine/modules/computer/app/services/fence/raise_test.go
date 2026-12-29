//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func (f *faults) Mutation(ctx context.Context, wait time.Duration) (repo.FenceLock, error) {
	lock, err := f.Repo.Mutation(ctx, wait)
	if err == nil && f.release != nil {
		lock = broken{lock, f.release}
	}
	return lock, err
}

func TestARaiseThatMayHaveLandedIsUnknownAndOneThatDidNotIsRefused(t *testing.T) {
	s, repo, _ := fixture(t)
	repo.write = errDisk
	if err := raise(s, "1", "t"); failure.Of(err) != failure.Refused || !errors.Is(err, errDisk) {
		t.Fatal(err)
	}
	repo.write = domain.Doubtful(errDisk)
	if err := raise(s, "1", "t"); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	repo.write, repo.release = nil, errDisk
	if err := raise(s, "1", "t"); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	if err := admitted(t, s); !errors.Is(err, domain.ErrActive) {
		t.Fatal(err)
	}
}

func TestRaiseExcludesAnAdmittedEffectAndIsExcludedByADrain(t *testing.T) {
	s, _, _ := fixture(t)
	held, err := s.Acquire(ctx, AcquireCommand{})
	if err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrBusy) {
		t.Fatal(err)
	}
	if err := held.Lock.Release(); err != nil {
		t.Fatal(err)
	}
	drain, err := s.Drain(ctx, DrainCommand{})
	if err != nil {
		t.Fatal(err)
	}
	if err := admitted(t, s); !errors.Is(err, domain.ErrDraining) {
		t.Fatal("admitted during a drain", err)
	}
	s.patience = 0
	if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrHeld) {
		t.Fatal(err)
	}
	if err := drain.Lock.Release(); err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "1", "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Drain(ctx, DrainCommand{}); !errors.Is(err, domain.ErrActive) {
		t.Fatal(err)
	}
}

// cancelled gives the caller up once the right to raise is held.
type cancelled struct {
	*faults
	cancel func()
}

func (c cancelled) Mutation(ctx context.Context, wait time.Duration) (repo.FenceLock, error) {
	lock, err := c.faults.Mutation(ctx, wait)
	c.cancel()
	return lock, err
}

// The wait for a directory that is held ends with the caller, with nothing
// written. From the held directory on a raise is finished, also past a tool
// that is still admitted for a moment.
func TestACallerThatGivesUpEndsTheWaitAndNotTheRaise(t *testing.T) {
	_, repo, root := fixture(t)
	left := filepath.Join(root, domain.Mutation)
	if err := os.Mkdir(left, 0o700); err != nil {
		t.Fatal(err)
	}
	s := New(repo, time.Now)
	waiting, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	command := RaiseCommand{Operation: domain.Operation{ID: "1", Task: "t"}}
	started := time.Now()
	if _, err := s.Raise(waiting, command); !errors.Is(err, context.DeadlineExceeded) || failure.Of(err) != failure.Refused || time.Since(started) > 5*time.Second {
		t.Fatal(err)
	}
	if names, _, err := repo.Entries(); err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
	if err := os.Remove(left); err != nil {
		t.Fatal(err)
	}
	tool, err := s.Acquire(ctx, AcquireCommand{})
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(30*time.Millisecond, func() { _ = tool.Lock.Release() })
	giving, give := context.WithCancel(ctx)
	if _, err := New(cancelled{repo, give}, time.Now).Raise(giving, command); err != nil {
		t.Fatal("a held raise was given up", err)
	}
}
