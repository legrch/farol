//go:build darwin || linux

package fence

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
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

func TestRaiseExcludesAnAdmittedEffect(t *testing.T) {
	s, _, _ := fixture(t)
	held, err := Borrow(s).Admit(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrBusy) {
		t.Fatal(err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "1", "t"); err != nil {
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
	tool, err := Borrow(s).Admit(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(30*time.Millisecond, func() { _ = tool.Release() })
	giving, give := context.WithCancel(ctx)
	if _, err := New(cancelled{repo, give}, time.Now).Raise(giving, command); err != nil {
		t.Fatal("a held raise was given up", err)
	}
}

func TestWhatTheNextStartFindsAfterAHolderDied(t *testing.T) {
	s, _, root := fixture(t)
	s.patience = 0
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(os.Environ(), "FENCE_SHELL_ROOT="+root, "FENCE_HOLDER_ROLE=raise")
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
		_ = input.Close()
	})
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatal(line, err)
	}
	if err := admitted(t, s); !errors.Is(err, domain.ErrActive) {
		t.Fatal("an effect ran beside the holder", err)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if err := admitted(t, s); err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrHeld) {
		t.Fatal(err)
	}
	if _, err := s.Archive(ctx, ArchiveCommand{}); err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "1", "t"); err != nil {
		t.Fatal(err)
	}
}
