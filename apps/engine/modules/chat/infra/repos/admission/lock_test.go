//go:build darwin || linux

package admission

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"golang.org/x/sys/unix"
)

// otherOwner opens the directory on its own descriptor, as another repository or
// process does.
func otherOwner(t *testing.T, root string) *os.File {
	t.Helper()
	file, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func tryLock(file *os.File) error { return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) }

func held(t *testing.T) (root, key string, holder *os.File) {
	t.Helper()
	root, key = records(t), keyOf("turn-a")
	if admit(openNow(t, root), key, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	holder = otherOwner(t, root)
	if err := tryLock(holder); err != nil {
		t.Fatal("a finished call kept the lock", err)
	}
	return root, key, holder
}

func TestLockWaitEndsAsUnavailable(t *testing.T) {
	root, key, _ := held(t)
	store := openNow(t, root)
	for _, call := range []func() bool{
		func() bool { return admit(store, keyOf("turn-b"), intentA) == repo.TurnUnavailable },
		func() bool { return release(store, key) == repo.ReleaseUnavailable },
	} {
		started := time.Now()
		if !call() {
			t.Fatal("answered without the lock")
		}
		if waited := time.Since(started); waited < patience || waited > 5*patience {
			t.Fatal("waited", waited)
		}
	}
	if onDisk(t, root, key) != "complete" || onDisk(t, root, keyOf("turn-b")) != "absent" {
		t.Fatal("changed without the lock")
	}
}

func TestLockWaitHonoursTheContext(t *testing.T) {
	root, key, _ := held(t)
	store := openNow(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	if got := store.Admit(ctx, keyOf("turn-b"), intentA); got != repo.TurnUnavailable {
		t.Fatal(got)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if got := store.Release(ctx, key); got != repo.ReleaseUnavailable {
		t.Fatal(got)
	}
	if waited := time.Since(started); waited >= patience {
		t.Fatal("waited past the context", waited)
	}
	if onDisk(t, root, key) != "complete" || onDisk(t, root, keyOf("turn-b")) != "absent" {
		t.Fatal("changed without the lock")
	}
}

func TestLockIsTakenOnceItsHolderLetsGo(t *testing.T) {
	root, key, holder := held(t)
	store := openNow(t, root)
	answer := make(chan repo.TurnAdmission, 1)
	go func() { answer <- admit(store, key, intentA) }()
	select {
	case got := <-answer:
		t.Fatal("answered without the lock", got)
	case <-time.After(100 * time.Millisecond):
	}
	if err := holder.Close(); err != nil {
		t.Fatal(err)
	}
	if got := <-answer; got != repo.TurnReplayed {
		t.Fatal(got)
	}
}

// The lock covers the sweep, the change and the last sync.
func TestLockIsHeldThroughTheLastSync(t *testing.T) {
	for _, c := range []struct{ call, step string }{
		{"admit", "unlink"}, {"admit", "directorySync"}, {"admit", "directorySynced"},
		{"release", "unlink"}, {"release", "directorySync"}, {"release", "directorySynced"},
	} {
		t.Run(c.call+" "+c.step, func(t *testing.T) {
			root, key := records(t), keyOf("turn-a")
			if admit(openNow(t, root), key, intentA) != repo.TurnAdmitted {
				t.Fatal("seed")
			}
			written(t, fileOf(root, key), past())
			other := otherOwner(t, root)
			store := openNow(t, root)
			reached := false
			intercept(store, c.step, func() error {
				reached = true
				if err := tryLock(other); !errors.Is(err, unix.EWOULDBLOCK) {
					t.Error("another owner could take the lock", err)
				}
				return nil
			})
			if c.call == "admit" {
				admit(store, key, intentA)
			} else {
				release(store, key)
			}
			if !reached {
				t.Fatal("the step was not reached")
			}
			if err := tryLock(other); err != nil {
				t.Fatal("the lock outlived the call", err)
			}
		})
	}
}
