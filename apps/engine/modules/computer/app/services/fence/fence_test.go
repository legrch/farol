//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

func (f *faults) Mutation(ctx context.Context, wait time.Duration) (repo.FenceLock, error) {
	lock, err := f.Repo.Mutation(ctx, wait)
	if err == nil && f.release != nil {
		lock = broken{lock, f.release}
	}
	return lock, err
}

func (f *faults) Admission(ctx context.Context, exclusive bool) (repo.FenceLock, bool, error) {
	lock, busy, err := f.Repo.Admission(ctx, exclusive)
	if lock != nil && f.admission != nil {
		lock = broken{lock, f.admission}
	}
	return lock, busy, err
}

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

// A record stands whatever it holds; a lock and an empty directory do not. What
// cannot be listed is not answered.
func TestOnlyARecordStands(t *testing.T) {
	s, _, root := fixture(t)
	standing := func() bool {
		t.Helper()
		result, err := s.Standing(ctx, StandingQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return result.Recorded
	}
	if standing() {
		t.Fatal("a root without a fence")
	}
	if err := raise(s, "1", "t"); err != nil {
		t.Fatal(err)
	}
	if !standing() {
		t.Fatal("a raised record")
	}
	if err := os.WriteFile(filepath.Join(root, domain.Directory, domain.Name("1")), []byte("torn"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !standing() {
		t.Fatal("a record that cannot be read")
	}
	if _, err := s.Lower(ctx, LowerCommand{OperationID: "1"}); err != nil {
		t.Fatal(err)
	}
	if standing() {
		t.Fatal("the lock the raise left")
	}
	if err := os.Remove(filepath.Join(root, domain.Directory, domain.Admission)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, domain.Directory)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, domain.Directory), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Standing(ctx, StandingQuery{}); !errors.Is(err, domain.ErrUnread) {
		t.Fatal(err)
	}
}

// One operation lowering its fence leaves every other one up.
func TestAFenceIsLoweredOnlyByItsOwnOperation(t *testing.T) {
	s, repo, _ := fixture(t)
	for _, id := range []string{"1", "2"} {
		if err := raise(s, id, "task"+id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Lower(ctx, LowerCommand{OperationID: "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lower(ctx, LowerCommand{OperationID: "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Release(ctx, ReleaseCommand{TaskID: "task1"}); err != nil {
		t.Fatal(err)
	}
	if err := admitted(t, s); !errors.Is(err, domain.ErrActive) {
		t.Fatal("the other fence fell", err)
	}
	repo.sync = errDisk
	if _, err := s.Lower(ctx, LowerCommand{OperationID: "2"}); failure.Of(err) != failure.Unknown {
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

func TestRemovalsThatPartlyHappenedAreUnknown(t *testing.T) {
	for _, run := range []func(*Service) error{
		func(s *Service) error { _, err := s.Release(ctx, ReleaseCommand{TaskID: "t"}); return err },
		func(s *Service) error { _, err := s.Reconcile(ctx, ReconcileCommand{}); return err },
	} {
		for removals, kind := range map[int]failure.Kind{0: failure.Refused, 1: failure.Unknown} {
			s, repo, _ := fixture(t)
			if err := errors.Join(raise(s, "1", "t"), raise(s, "2", "t")); err != nil {
				t.Fatal(err)
			}
			repo.removals = removals
			if err := run(s); failure.Of(err) != kind {
				t.Fatal(removals, err)
			}
		}
	}
}

func TestAReconcileRaisesBeforeItRemoves(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := raise(s, "stale", "t"); err != nil {
		t.Fatal(err)
	}
	wanted := []domain.Operation{{ID: "1", Task: "t"}, {ID: "2", Task: "t"}}
	for writes, kind := range []failure.Kind{failure.Refused, failure.Unknown} {
		repo.write, repo.writes = errDisk, writes
		if _, err := s.Reconcile(ctx, ReconcileCommand{Unresolved: wanted}); failure.Of(err) != kind {
			t.Fatal(writes, err)
		}
		if _, entry := repo.Inspect(domain.Name("stale")); entry != domain.Raised {
			t.Fatal("removed before the raises", entry)
		}
	}
	repo.write = nil
	twice := append(wanted, domain.Operation{ID: "1", Task: "other"})
	if _, err := s.Reconcile(ctx, ReconcileCommand{Unresolved: twice}); err != nil {
		t.Fatal(err)
	}
	if record, _ := repo.Inspect(domain.Name("1")); record.Task != "other" {
		t.Fatal("the last naming of an operation does not count", record)
	}
	if _, entry := repo.Inspect(domain.Name("stale")); entry != domain.Gone {
		t.Fatal(entry)
	}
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

// A refused admission that could not be given up is told as that, and keeps why
// it was refused.
func TestARefusedAdmissionThatStaysHeldIsUnknown(t *testing.T) {
	s, repo, _ := fixture(t)
	if _, err := s.Raise(ctx, RaiseCommand{Operation: domain.Operation{ID: "summary", Task: "task"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire(ctx, AcquireCommand{}); !errors.Is(err, domain.ErrActive) || errors.Is(err, domain.ErrRelease) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	repo.admission = errDisk
	if _, err := s.Acquire(ctx, AcquireCommand{}); !errors.Is(err, domain.ErrRelease) || !errors.Is(err, domain.ErrActive) || !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

// An admission whose holder dropped it is still held: only Release or the end of
// the process gives the lock up.
func TestADroppedAdmissionStillHoldsTheFence(t *testing.T) {
	s, _, _ := fixture(t)
	func() {
		if _, err := s.Acquire(ctx, AcquireCommand{}); err != nil {
			t.Fatal(err)
		}
	}()
	for range 2 {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
	}
	_, err := s.Raise(ctx, RaiseCommand{Operation: domain.Operation{ID: "op", Task: "task"}})
	if !errors.Is(err, domain.ErrBusy) {
		t.Fatal("the dropped admission gave the fence up", err)
	}
}
