//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
)

var ctx = context.Background()

// faults is the real repo with one step that fails after doing its work, or
// without doing it.
type faults struct {
	*fencerepo.Repo
	write     error
	sync      error
	release   error
	admission error // answered by the release of an admission
	removals  int   // how many removals succeed before one fails
	writes    int   // how many writes succeed before one fails
	closing   error // answered by a removal that was made
}

var errDisk = errors.New("disk")

type broken struct {
	repoport.FenceLock
	err error
}

func (b broken) Release() error { return errors.Join(b.FenceLock.Release(), b.err) }

func (f *faults) WriteRecord(record fence.Record) error {
	if f.write != nil {
		if f.writes--; f.writes < 0 {
			return f.write
		}
	}
	return f.Repo.WriteRecord(record)
}

func (f *faults) SyncEntries() error {
	if f.sync != nil {
		return f.sync
	}
	return f.Repo.SyncEntries()
}

func (f *faults) RemoveEntry(name string) (bool, error) {
	if f.removals--; f.removals == -1 {
		return false, errDisk
	}
	removed, err := f.Repo.RemoveEntry(name)
	return removed, errors.Join(err, f.closing)
}

func fixture(t *testing.T) (*Capability, *faults, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	real, err := fencerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	faulty := &faults{
		Repo:     real,
		removals: 1000,
	}
	return New(faulty, time.Now), faulty, root
}

func raise(s *Capability, id, task string) error {
	err := s.Raise(ctx, fence.Operation{
		ID:   id,
		Task: task,
	})
	return err
}

func admitted(t *testing.T, s *Capability) error {
	t.Helper()
	result, err := s.Admit(ctx, nil)
	if err != nil {
		return err
	}
	if err := result.Release(); err != nil {
		t.Fatal(err)
	}
	return nil
}

// Once a record was raised or removed, a later failure cannot answer that
// nothing happened.
func TestAFailureAfterAChangeIsUnknown(t *testing.T) {
	s, store, _ := fixture(t)
	raise := func(id string) {
		if err := s.Raise(ctx, fence.Operation{
			ID:   id,
			Task: "task",
		}); err != nil {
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
	store.removals = 0
	err := s.Reconcile(ctx, []fence.Operation{{ID: "kept", Task: "task"}})
	unknown(err)
	store.removals, store.closing = 10, errDisk
	err = s.Lower(ctx, "stale")
	unknown(err)
	err = s.Release(ctx, "task")
	unknown(err)
}

// An admission whose holder dropped it is still held: only Release or the end of
// the process gives the lock up.
func TestADroppedAdmissionStillHoldsTheFence(t *testing.T) {
	s, _, _ := fixture(t)
	func() {
		if _, err := s.Admit(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}()
	for range 2 {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
	}
	err := s.Raise(ctx, fence.Operation{
		ID:   "op",
		Task: "task",
	})
	if !errors.Is(err, domain.ErrFenceBusy) {
		t.Fatal("the dropped admission gave the fence up", err)
	}
}

// A call that only reads gives way to whoever takes the fence alone, and is told
// who.
func TestATakerEndsTheCallsThatOnlyRead(t *testing.T) {
	for name, taker := range map[string]struct {
		take func(*Capability) error
		why  error
	}{
		"raise": {func(s *Capability) error { return raise(s, "1", "t") }, domain.ErrFenceActive},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := fixture(t)
			ended := make(chan error, 1)
			held, err := s.Admit(ctx, func(why error) { ended <- why })
			if err != nil {
				t.Fatal(err)
			}
			told := make(chan error, 1)
			go func() {
				why := <-ended
				told <- errors.Join(why, held.Release())
			}()
			if err := taker.take(s); err != nil {
				t.Fatal("the read held the taker off:", err)
			}
			if why := <-told; !errors.Is(why, taker.why) {
				t.Fatal("told", why)
			}
		})
	}
}

// reading asks for the admission of a read and says when it was given.
func reading(t *testing.T, s *Capability) <-chan struct{} {
	t.Helper()
	admitted := make(chan struct{})
	go func() {
		defer close(admitted)
		held, err := s.Admit(ctx, func(error) {})
		if err != nil {
			t.Error(err)
			return
		}
		if err := held.Release(); err != nil {
			t.Error(err)
		}
	}()
	return admitted
}

func TestAReadWaitsWhileTheFenceIsTakenAndNoLongerThanTheTaker(t *testing.T) {
	s, _, _ := fixture(t)
	open := s.clear(ctx, domain.ErrFenceActive)
	admitted := reading(t, s)
	select {
	case <-admitted:
		t.Fatal("a read was admitted past a taker")
	case <-time.After(50 * time.Millisecond):
	}
	open()
	select {
	case <-admitted:
	case <-time.After(time.Second):
		t.Fatal("a read was not admitted once the taker was done")
	}

	// A taker that never finishes keeps a read out only until its deadline.
	taker, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	s.clear(taker, domain.ErrFenceActive)
	<-reading(t, s)
	if took := time.Since(began); took < 200*time.Millisecond || took > time.Second {
		t.Fatal("admitted after", took)
	}
}

// A read that does not go leaves the taker refused as before.
func TestATakerDoesNotWaitForAReadThatStays(t *testing.T) {
	s, _, _ := fixture(t)
	s.yield = 50 * time.Millisecond
	held, err := s.Admit(ctx, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "1", "task"); !errors.Is(err, domain.ErrFenceBusy) {
		t.Fatal(err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
}

// TestMain also runs the test binary as another owner's process: it admits one
// effect, marks a shell command and lives until it is killed.
func TestMain(m *testing.M) {
	root := os.Getenv("FENCE_SHELL_ROOT")
	if root == "" {
		os.Exit(m.Run())
	}
	fileRepo, err := fencerepo.New(root)
	if err != nil {
		os.Exit(2)
	}
	owner := New(fileRepo, time.Now)
	if role := os.Getenv("FENCE_HOLDER_ROLE"); role != "" {
		os.Exit(hold(fileRepo))
	}
	held, err := owner.Admit(ctx, nil)
	if err != nil {
		os.Exit(3)
	}
	// An earlier version marked its commands with this file.
	if err := os.WriteFile(filepath.Join(root, fence.Directory, "shell-"+fence.Name("cmd")), []byte(`{"schema":1,"operationId":"cmd"}`), 0o600); err != nil {
		os.Exit(4)
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = held.Release()
	os.Exit(0)
}

// hold takes what a raise under way holds, and lives until killed.
func hold(fileRepo *fencerepo.Repo) int {
	if _, err := fileRepo.LockMutation(ctx, 0); err != nil {
		return 3
	}
	if admission, err := fileRepo.LockAdmission(ctx, true); err != nil || admission.Busy {
		return 4
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}
