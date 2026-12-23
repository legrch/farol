//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	fence "github.com/legrch/farol/modules/computer/app/services/fence"
	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
	files "github.com/legrch/farol/modules/computer/infra/repos/fence"
	markers "github.com/legrch/farol/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

var (
	ctx     = context.Background()
	a       = strings.Repeat("a", 64)
	b       = strings.Repeat("b", 64)
	errDisk = errors.New("disk")
)

// faults is the real repo with failures and interruptions at chosen steps.
type faults struct {
	*markers.Repo
	sync, unmark, release error
	// Each runs once: before a mark, and before the lock is given up.
	marking, releasing func(name string)
	// Each runs once: before the exclusive lock is asked for, after a lock was
	// given up, and as the fenced work is read.
	locking, unlocked, fenced func()
}

func (f *faults) Fenced() ([]string, error) {
	if hook := f.fenced; hook != nil {
		f.fenced = nil
		hook()
	}
	return f.Repo.Fenced()
}

type broken struct {
	repo.LifetimeLock
	owner *faults
}

func (b broken) Release() error {
	if hook := b.owner.releasing; hook != nil {
		b.owner.releasing = nil
		hook("")
	}
	err := errors.Join(b.LifetimeLock.Release(), b.owner.release)
	if hook := b.owner.unlocked; hook != nil {
		b.owner.unlocked = nil
		hook()
	}
	return err
}

func (f *faults) Lock(ctx context.Context, exclusive bool, wait time.Duration) (repo.LifetimeLock, error) {
	if hook := f.locking; hook != nil && exclusive {
		f.locking = nil
		hook()
	}
	lock, err := f.Repo.Lock(ctx, exclusive, wait)
	if err != nil {
		return nil, err
	}
	return broken{lock, f}, nil
}

func (f *faults) Mark(name string) (bool, error) {
	if hook := f.marking; hook != nil {
		f.marking = nil
		hook(name)
	}
	return f.Repo.Mark(name)
}

func (f *faults) Sync() error {
	if f.sync != nil {
		return f.sync
	}
	return f.Repo.Sync()
}

func (f *faults) Unmark(name string) error {
	if f.unmark != nil {
		return f.unmark
	}
	return f.Repo.Unmark(name)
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
	return at(t, root)
}

// at is one more owner of a root.
func at(t *testing.T, root string) (*Service, *faults, string) {
	t.Helper()
	history, err := files.New(root)
	if err != nil {
		t.Fatal(err)
	}
	real, err := markers.New(root)
	if err != nil {
		t.Fatal(err)
	}
	repo := &faults{Repo: real}
	s, err := New(repo, fence.Borrow(fence.New(history, time.Now)))
	if err != nil {
		t.Fatal(err)
	}
	return s, repo, root
}

// current is the revision an asker that is up to date carries.
func current(s *Service) Revision {
	revision := Revision{Lifetime: s.id}
	s.with(func(state *domain.State) { revision.Stop = state.Stops() })
	return revision
}

func prepare(s *Service, digest string) error {
	_, err := s.Prepare(ctx, PrepareCommand{Digest: digest, Seen: current(s)})
	return err
}

func confirm(s *Service, wait time.Duration) error {
	_, err := s.Confirm(ctx, ConfirmCommand{Seen: current(s), Patience: wait})
	return err
}

func join(t *testing.T, s *Service, digest string) *Member {
	t.Helper()
	result, err := s.Join(ctx, JoinCommand{Digest: digest})
	if err != nil {
		t.Fatal(err)
	}
	return result.Member
}

func observe(t *testing.T, s *Service) ObserveResult {
	t.Helper()
	result, err := s.Observe(ctx, ObserveQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return *result
}

func stop(t *testing.T, s *Service) {
	t.Helper()
	if _, err := s.Stop(ctx, StopCommand{}); err != nil {
		t.Fatal(err)
	}
}

// A Stop that arrives while a preparation waits for a member wins: admission
// stays closed and the new contract is never published.
func TestAStopWinsOverAWaitingPreparation(t *testing.T) {
	s, _, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	member := join(t, s, a)
	done := make(chan error, 1)
	go func() { done <- prepare(s, b) }()
	time.Sleep(60 * time.Millisecond)
	stop(t, s)
	if _, err := s.Leave(ctx, LeaveCommand{Member: member}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, domain.ErrStopped) {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Stopping || !got.Unconfirmed {
		t.Fatal(got)
	}
	for _, digest := range []string{a, b} {
		if _, err := s.Join(ctx, JoinCommand{Digest: digest}); err == nil {
			t.Fatal("joined", digest)
		}
	}
}

// The Stop lands after the preparation removed the old marker.
func TestAStopDuringAPublicationRevokesWhatItPublished(t *testing.T) {
	s, repo, _ := fixture(t)
	repo.marking = func(name string) {
		if name == domain.Prepared(a) {
			stop(t, s)
		}
	}
	err := prepare(s, a)
	if !errors.Is(err, domain.ErrStopped) {
		t.Fatal(err)
	}
	if failure.Of(err) != failure.Unknown {
		t.Fatal("something was written", err)
	}
	if revoked, err := repo.Marker(domain.Revoked(a)); !revoked || err != nil {
		t.Fatal(revoked, err)
	}
	if got := observe(t, s); !got.Stopping || !got.Unconfirmed {
		t.Fatal(got)
	}
}

func TestPrepareOutcomes(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := prepare(s, "x"); !errors.Is(err, domain.ErrDigest) {
		t.Fatal(err)
	}
	repo.sync = errDisk
	if err := prepare(s, a); !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	repo.sync, repo.release = nil, errDisk
	if err := prepare(s, b); !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	// Nothing to revoke and nothing written: a plain refusal.
	s, _, root := fixture(t)
	shells := filepath.Join(root, "execution-fence")
	if err := errors.Join(os.Mkdir(shells, 0o700), os.WriteFile(filepath.Join(shells, "shell-x"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := prepare(s, a); !errors.Is(err, domain.ErrShell) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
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

func TestJoinRefusesBeforeItMarks(t *testing.T) {
	s, repo, _ := fixture(t)
	for digest, want := range map[string]error{"x": domain.ErrDigest, a: domain.ErrPrepared} {
		if _, err := s.Join(ctx, JoinCommand{Digest: digest}); !errors.Is(err, want) || failure.Of(err) != failure.Refused {
			t.Fatal(digest, err)
		}
	}
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	repo.release = errDisk
	if _, err := s.Join(ctx, JoinCommand{Digest: b}); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	entries, err := repo.Entries()
	if err != nil || strings.Contains(strings.Join(entries, " "), "active-") {
		t.Fatal(entries, err)
	}
}

func TestNewNeedsAnIdentity(t *testing.T) {
	if _, err := New(noIdentity{}, nil); !errors.Is(err, fs.ErrPermission) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
}

type noIdentity struct{ repo.Lifecycle }

func (noIdentity) Identity() (string, error) { return "", fs.ErrPermission }
