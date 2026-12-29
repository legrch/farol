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

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	fence "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	markers "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
)

var (
	ctx     = context.Background()
	a       = strings.Repeat("a", 64)
	b       = strings.Repeat("b", 64)
	errDisk = errors.New("disk")
)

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

func (noIdentity) Identity() (string, error) { return "", fs.ErrPermission }

// onItsOwn marks the process that runs one test by itself.
const onItsOwn = "FAROL_TEST_ON_ITS_OWN"

func freshStart(s *Service) error {
	_, err := s.Fresh(ctx, FreshCommand{Admit: func(context.Context) error { return nil }})
	return err
}

// An earlier version published what a cut write left. A revocation or a member's
// marker left so does not close the start.
func TestWhatAnEarlierVersionCutShortLeavesTheStartOpen(t *testing.T) {
	s, _, root := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		domain.Revoked(a): "",
		domain.Instance("00000000-0000-4000-8000-000000000001"): "",
		domain.Instance("00000000-0000-4000-8000-000000000002"): "1",
	} {
		if err := os.WriteFile(filepath.Join(root, domain.Directory, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	next, _, _ := at(t, root)
	if err := errors.Join(freshStart(next), prepare(next, b)); err != nil {
		t.Fatal(err)
	}
	stop(t, next)
	if err := confirm(next, 0); err != nil {
		t.Fatal(err)
	}
}
