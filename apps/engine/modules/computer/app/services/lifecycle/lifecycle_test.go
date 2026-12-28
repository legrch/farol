//go:build darwin || linux

package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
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

// faults is the real repo with failures and interruptions at chosen steps.
type faults struct {
	*markers.Repo
	sync, unmark, release error
	// Each runs once: before a mark, and before the lock is given up.
	marking, releasing func(name string)
	// Each runs once: before the exclusive lock is asked for, after a lock was
	// given up, as the fenced work is read, and after a marker was read.
	locking, unlocked, fenced, marked func()
}

func (f *faults) Marker(name string) (bool, error) {
	held, err := f.Repo.Marker(name)
	if hook := f.marked; hook != nil {
		f.marked = nil
		hook()
	}
	return held, err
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

// onItsOwn marks the process that runs one test by itself.
const onItsOwn = "FAROL_TEST_ON_ITS_OWN"

// alone runs the calling test again in a process of its own and reports whether
// this is that process. What full limits is the whole process's: in the one the
// package runs in, the test log and other tests could not write either.
func alone(t *testing.T) bool {
	t.Helper()
	if os.Getenv(onItsOwn) == t.Name() {
		return true
	}
	again := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	again.Env = append(os.Environ(), onItsOwn+"="+t.Name())
	out, err := again.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("--- PASS: "+t.Name()+" ")) {
		t.Fatalf("%v\n%s", err, out)
	}
	return false
}

// full runs step on a disk that takes no byte of any file: a file can still be
// made, and its write fails. Only a test that runs alone may ask for it.
func full(t *testing.T, step func()) {
	t.Helper()
	if os.Getenv(onItsOwn) != t.Name() {
		t.Fatal("a full disk outside a process of its own")
	}
	var was syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 0, Max: was.Max}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
			t.Fatal(err)
		}
	}()
	step()
}

// markersOf are the names under the lifetime, the lock's apart.
func markersOf(t *testing.T, repo *faults) []string {
	t.Helper()
	entries, err := repo.Entries()
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(entries, func(name string) bool { return name == domain.Lock })
}

func freshStart(s *Service) error {
	_, err := s.Fresh(ctx, FreshCommand{Admit: func(context.Context) error { return nil }})
	return err
}

// A preparation and a join on a full disk publish nothing that would later close
// the start: the same files serve once there is room.
func TestAPreparationAndAJoinOnAFullDiskPublishNothing(t *testing.T) {
	if !alone(t) {
		return
	}
	s, repo, root := fixture(t)
	var err error
	full(t, func() { err = prepare(s, a) })
	if !errors.Is(err, syscall.EFBIG) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	if left := markersOf(t, repo); len(left) != 0 {
		t.Fatal("left of a preparation that failed", left)
	}
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	full(t, func() { _, err = s.Join(ctx, JoinCommand{Digest: a}) })
	if !errors.Is(err, syscall.EFBIG) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	if left := markersOf(t, repo); !slices.Equal(left, []string{domain.Prepared(a)}) {
		t.Fatal("left of a join that failed", left)
	}
	next, _, _ := at(t, root)
	if err := freshStart(next); err != nil {
		t.Fatal("the start after it", err)
	}

	// Over an earlier contract the revocation is cut short first. It stands.
	s, repo, root = fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	full(t, func() { err = prepare(s, b) })
	if !errors.Is(err, syscall.EFBIG) {
		t.Fatal(err)
	}
	if left := markersOf(t, repo); !slices.Equal(left, []string{domain.Prepared(a), domain.Revoked(a)}) {
		t.Fatal("left of a preparation that failed", left)
	}
	if _, err := s.Join(ctx, JoinCommand{Digest: a}); !errors.Is(err, domain.ErrRevoked) {
		t.Fatal("a cut revocation admitted", err)
	}
	next, _, _ = at(t, root)
	if err := errors.Join(freshStart(next), prepare(next, b)); err != nil {
		t.Fatal(err)
	}
	join(t, next, b)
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

// A member lives by its lock and by nothing its marker says: one whose marker is
// cut short is not overlooked.
func TestACutMemberMarkerHidesNoLivingMember(t *testing.T) {
	s, _, root := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	member := join(t, s, a)
	if err := os.Truncate(filepath.Join(root, domain.Directory, member.marker), 0); err != nil {
		t.Fatal(err)
	}
	next, _, _ := at(t, root)
	if _, err := next.Fresh(ctx, FreshCommand{Patience: 50 * time.Millisecond, Admit: func(context.Context) error {
		t.Error("admitted beside a living member")
		return nil
	}}); !errors.Is(err, domain.ErrMember) {
		t.Fatal(err)
	}
	stop(t, s)
	if err := confirm(s, 50*time.Millisecond); !errors.Is(err, domain.ErrMember) {
		t.Fatal(err)
	}
	if _, err := s.Drop(ctx, DropCommand{Member: member}); err != nil {
		t.Fatal(err)
	}
	if err := confirm(s, 0); err != nil {
		t.Fatal(err)
	}
}

// An earlier version wrote a preparation's marker at its own name, so a full
// disk or a kill left one cut short there. It admits nobody: it is revoked as
// the others are, and closes neither a start nor the proof of a Stop.
func TestACutPreparationAnEarlierVersionLeftIsRevoked(t *testing.T) {
	for _, content := range []string{"", "1"} {
		s, repo, root := fixture(t)
		// As it stands there: the lifetime of a contract that was revoked for the
		// next one, whose own marker was never written whole.
		if err := prepare(s, b); err != nil {
			t.Fatal(err)
		}
		for name, held := range map[string]string{domain.Revoked(b): domain.Content, domain.Prepared(a): content} {
			if err := os.WriteFile(filepath.Join(root, domain.Directory, name), []byte(held), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Join(ctx, JoinCommand{Digest: a}); !errors.Is(err, domain.ErrMarker) {
			t.Fatalf("%q admitted: %v", content, err)
		}
		next, _, _ := at(t, root)
		if err := freshStart(next); err != nil {
			t.Fatalf("%q closes the start: %v", content, err)
		}
		if !slices.Contains(markersOf(t, repo), domain.Revoked(a)) {
			t.Fatal(content, "is not revoked", markersOf(t, repo))
		}
		if _, err := next.Join(ctx, JoinCommand{Digest: a}); !errors.Is(err, domain.ErrMarker) {
			t.Fatalf("%q admitted: %v", content, err)
		}
		if err := prepare(next, strings.Repeat("c", 64)); err != nil {
			t.Fatal(content, err)
		}
		stop(t, next)
		if err := confirm(next, 0); err != nil {
			t.Fatal(content, err)
		}
		// Only a beginning of the content is what a writer left.
		if err := os.WriteFile(filepath.Join(root, domain.Directory, domain.Prepared(a)), []byte("2"), 0o600); err != nil {
			t.Fatal(err)
		}
		last, _, _ := at(t, root)
		if err := freshStart(last); !errors.Is(err, domain.ErrMarker) {
			t.Fatal("a foreign preparation was taken", err)
		}
	}
}
