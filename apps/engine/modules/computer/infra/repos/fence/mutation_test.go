//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// The mutation lock of a dead process is never taken from it.
func TestAMutationLockOutlivesItsHolder(t *testing.T) {
	ctx := context.Background()
	repo := fixture(t)
	kill := hold(t, repo, "mutation")
	if _, err := repo.LockMutation(ctx, 0); !errors.Is(err, domain.ErrFenceHeld) {
		t.Fatal(err)
	}
	kill()
	if _, err := repo.LockMutation(ctx, 2*between); !errors.Is(err, domain.ErrFenceHeld) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := repo.LockMutation(cancelled, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.Remove(repo.mutation); err != nil {
		t.Fatal(err)
	}
	lock, err := repo.LockMutation(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(lock.Release(), lock.Release()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(repo.mutation); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestMutationRefusesAnUnsafeRootAndAFailedSyncLeavesNoLock(t *testing.T) {
	repo := fixture(t)
	if err := os.Chmod(repo.root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.LockMutation(context.Background(), 0); !errors.Is(err, domain.ErrFenceUnsafe) {
		t.Fatal(err)
	}
	if err := os.Chmod(repo.root, 0o700); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("sync refused")
	repo.sync = func(int) error { return refused }
	if _, err := repo.LockMutation(context.Background(), 0); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(repo.mutation); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("lock stayed", err)
	}
}
