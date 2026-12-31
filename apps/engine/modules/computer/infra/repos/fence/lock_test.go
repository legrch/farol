//go:build darwin || linux

package fence

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// TestMain also runs the test binary as the second process of a lock test: it
// takes the named exclusion under the root it was given and holds it until it
// is killed or its input ends.
func TestMain(m *testing.M) {
	how := os.Getenv("FENCE_HOLD")
	if how == "" {
		os.Exit(m.Run())
	}
	repo, err := New(os.Getenv("FENCE_ROOT"))
	if err != nil {
		os.Exit(2)
	}
	if how == "mutation" {
		_, err = repo.Mutation(context.Background(), 0)
	} else {
		var busy bool
		_, busy, err = repo.Admission(context.Background(), how == "exclusive")
		if busy {
			os.Exit(3)
		}
	}
	if err != nil {
		os.Exit(4)
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// hold starts another process that holds an exclusion, and answers how to kill
// it.
func hold(t *testing.T, repo *Repo, how string) func() {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(os.Environ(), "FENCE_HOLD="+how, "FENCE_ROOT="+repo.root)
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
	killed := false
	kill := func() {
		if !killed {
			killed = true
			_ = child.Process.Kill()
			_ = child.Wait()
			_ = input.Close()
		}
	}
	t.Cleanup(kill)
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatal(line, err)
	}
	return kill
}

func TestAdmissionExcludesAcrossProcessesUntilTheHolderDies(t *testing.T) {
	ctx := context.Background()
	for _, held := range []struct {
		how              string
		shared, excluded bool
	}{{"shared", true, false}, {"exclusive", false, false}} {
		repo := fixture(t)
		kill := hold(t, repo, held.how)
		shared, busy, err := repo.Admission(ctx, false)
		if err != nil || busy == held.shared {
			t.Fatal(held.how, "shared", busy, err)
		}
		if !busy {
			if err := errors.Join(shared.Release(), shared.Release()); err != nil {
				t.Fatal(err)
			}
		}
		if lock, busy, err := repo.Admission(ctx, true); err != nil || !busy || lock != nil {
			t.Fatal(held.how, "exclusive", busy, err)
		}
		kill()
		lock, busy, err := repo.Admission(ctx, true)
		if err != nil || busy {
			t.Fatal(held.how, "after the death", busy, err)
		}
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
	}
}

// The mutation lock of a dead process is never taken from it.
func TestAMutationLockOutlivesItsHolder(t *testing.T) {
	ctx := context.Background()
	repo := fixture(t)
	kill := hold(t, repo, "mutation")
	if _, err := repo.Mutation(ctx, 0); !errors.Is(err, domain.ErrFenceHeld) {
		t.Fatal(err)
	}
	kill()
	if _, err := repo.Mutation(ctx, 2*between); !errors.Is(err, domain.ErrFenceHeld) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := repo.Mutation(cancelled, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.Remove(repo.mutation); err != nil {
		t.Fatal(err)
	}
	lock, err := repo.Mutation(ctx, 0)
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
	if _, err := repo.Mutation(context.Background(), 0); !errors.Is(err, domain.ErrFenceUnsafe) {
		t.Fatal(err)
	}
	if err := os.Chmod(repo.root, 0o700); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("sync refused")
	repo.sync = func(int) error { return refused }
	if _, err := repo.Mutation(context.Background(), 0); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(repo.mutation); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("lock stayed", err)
	}
}
