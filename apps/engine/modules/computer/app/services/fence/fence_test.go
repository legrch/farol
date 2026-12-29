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
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
)

var ctx = context.Background()

// faults is the real repo with one step that fails after doing its work, or
// without doing it.
type faults struct {
	*files.Repo
	write, sync, release error
	admission            error // answered by the release of an admission
	removals             int   // how many removals succeed before one fails
	writes               int   // how many writes succeed before one fails
	closing              error // answered by a removal that was made
}

var errDisk = errors.New("disk")

type broken struct {
	repo.FenceLock
	err error
}

func (b broken) Release() error { return errors.Join(b.FenceLock.Release(), b.err) }

func (f *faults) Write(record domain.Record) error {
	if f.write != nil {
		if f.writes--; f.writes < 0 {
			return f.write
		}
	}
	return f.Repo.Write(record)
}

func (f *faults) Sync() error {
	if f.sync != nil {
		return f.sync
	}
	return f.Repo.Sync()
}

func (f *faults) Remove(name string) (bool, error) {
	if f.removals--; f.removals == -1 {
		return false, errDisk
	}
	removed, err := f.Repo.Remove(name)
	return removed, errors.Join(err, f.closing)
}

func fixture(t *testing.T) (*Service, *faults, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	real, err := files.New(root)
	if err != nil {
		t.Fatal(err)
	}
	repo := &faults{Repo: real, removals: 1000}
	return New(repo, time.Now), repo, root
}

func raise(s *Service, id, task string) error {
	_, err := s.Raise(ctx, RaiseCommand{Operation: domain.Operation{ID: id, Task: task}})
	return err
}

func admitted(t *testing.T, s *Service) error {
	t.Helper()
	result, err := s.Acquire(ctx, AcquireCommand{})
	if err != nil {
		return err
	}
	if err := result.Lock.Release(); err != nil {
		t.Fatal(err)
	}
	return nil
}

// Once a record was raised or removed, a later failure cannot answer that
// nothing happened.
func TestAFailureAfterAChangeIsUnknown(t *testing.T) {
	s, repo, _ := fixture(t)
	raise := func(id string) {
		if _, err := s.Raise(ctx, RaiseCommand{Operation: domain.Operation{ID: id, Task: "task"}}); err != nil {
			t.Fatal(err)
		}
	}
	unknown := func(err error) {
		t.Helper()
		if !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
			t.Fatal(err)
		}
	}
	raise("stale")
	repo.removals = 0
	_, err := s.Reconcile(ctx, ReconcileCommand{Unresolved: []domain.Operation{{ID: "kept", Task: "task"}}})
	unknown(err)
	repo.removals, repo.closing = 10, errDisk
	_, err = s.Lower(ctx, LowerCommand{OperationID: "stale"})
	unknown(err)
	_, err = s.Release(ctx, ReleaseCommand{TaskID: "task"})
	unknown(err)
	if _, err := s.Reserve(ctx, ReserveCommand{OperationID: "shell"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Clear(ctx, ClearCommand{OperationID: "shell"})
	unknown(err)
}
