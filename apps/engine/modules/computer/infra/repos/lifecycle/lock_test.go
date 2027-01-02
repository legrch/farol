//go:build darwin || linux

package lifecycle

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// TestMain also runs the test binary as a second process that holds the
// lifetime lock until it is killed or its input ends.
func TestMain(m *testing.M) {
	how := os.Getenv("LIFETIME_HOLD")
	if how == "" {
		os.Exit(m.Run())
	}
	files, err := New(os.Getenv("LIFETIME_ROOT"))
	if err != nil {
		os.Exit(2)
	}
	if _, err := files.LockLifetime(context.Background(), repoport.LockLifetimeParams{
		Exclusive: how == "exclusive",
		Wait:      0,
	}); err != nil {
		os.Exit(3)
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func hold(t *testing.T, files *Repo, how string) func() {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(os.Environ(), "LIFETIME_HOLD="+how, "LIFETIME_ROOT="+files.root)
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

func TestAnotherProcessHoldsTheLifetimeUntilItDies(t *testing.T) {
	ctx := context.Background()
	for _, held := range []struct {
		how    string
		shared bool
	}{{"shared", true}, {"exclusive", false}} {
		files := fixture(t)
		kill := hold(t, files, held.how)
		shared, err := files.LockLifetime(ctx, repoport.LockLifetimeParams{
			Exclusive: false,
			Wait:      0,
		})
		if (err == nil) != held.shared {
			t.Fatal(held.how, err)
		}
		if err == nil {
			if err := errors.Join(shared.Release(), shared.Release()); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := files.LockLifetime(ctx, repoport.LockLifetimeParams{
			Exclusive: true,
			Wait:      0,
		}); !errors.Is(err, domain.ErrLifecycleMember) {
			t.Fatal(held.how, err)
		}
		kill()
		lock, err := files.LockLifetime(ctx, repoport.LockLifetimeParams{
			Exclusive: true,
			Wait:      0,
		})
		if err != nil {
			t.Fatal(held.how, "after the death", err)
		}
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLockWaitsUntilItsBoundOrItsContext(t *testing.T) {
	files := fixture(t)
	first, err := files.LockLifetime(context.Background(), repoport.LockLifetimeParams{
		Exclusive: true,
		Wait:      0,
	})
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(40*time.Millisecond, func() { _ = first.Release() })
	second, err := files.LockLifetime(context.Background(), repoport.LockLifetimeParams{
		Exclusive: true,
		Wait:      0,
	})
	if err != nil {
		t.Fatal("a lock that looked held for a moment", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := files.LockLifetime(cancelled, repoport.LockLifetimeParams{
		Exclusive: true,
		Wait:      time.Minute,
	}); !errors.Is(err, context.Canceled) || !errors.Is(err, domain.ErrLifecycleMember) {
		t.Fatal(err)
	}
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestALockOthersCanReachVerifiesNothing(t *testing.T) {
	files := fixture(t)
	if err := files.EnsureDirectory(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(files.directory, lifecycle.Lock)
	if err := errors.Join(os.WriteFile(path, nil, 0o600), os.Chmod(path, 0o644)); err != nil {
		t.Fatal(err)
	}
	if _, err := files.LockLifetime(context.Background(), repoport.LockLifetimeParams{
		Exclusive: false,
		Wait:      0,
	}); !errors.Is(err, domain.ErrLifecycleMember) || !errors.Is(err, domain.ErrLifecycleLock) {
		t.Fatal(err)
	}
}
