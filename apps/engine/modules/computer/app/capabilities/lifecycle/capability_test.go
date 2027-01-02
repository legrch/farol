//go:build darwin || linux

package lifecycle

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
)

func (f *faults) HasMarker(name string) (bool, error) {
	held, err := f.Repo.HasMarker(name)
	if hook := f.marked; hook != nil {
		f.marked = nil
		hook()
	}
	return held, err
}

func TestNewNeedsAnIdentity(t *testing.T) {
	if _, err := New(noIdentity{}, nil); !errors.Is(err, fs.ErrPermission) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
}

type noIdentity struct {
	repoport.Lifecycle
}

// faults is the real repo with failures and interruptions at chosen steps.
type faults struct {
	*lifecyclerepo.Repo
	sync    error
	unmark  error
	release error
	// Each runs once: before a mark, and before the lock is given up.
	marking   func(name string)
	releasing func(name string)
	// Each runs once: before the exclusive lock is asked for, after a lock was
	// given up, as the fenced work is read, and after a marker was read.
	locking  func()
	unlocked func()
	fenced   func()
	marked   func()
}

var (
	ctx     = context.Background()
	a       = strings.Repeat("a", 64)
	b       = strings.Repeat("b", 64)
	errDisk = errors.New("disk")
)

func (f *faults) ListFences() ([]string, error) {
	if hook := f.fenced; hook != nil {
		f.fenced = nil
		hook()
	}
	return f.Repo.ListFences()
}

type broken struct {
	repoport.LifetimeLock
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

func (f *faults) LockLifetime(ctx context.Context, p repoport.LockLifetimeParams) (repoport.LifetimeLock, error) {
	if hook := f.locking; hook != nil && p.Exclusive {
		f.locking = nil
		hook()
	}
	lock, err := f.Repo.LockLifetime(ctx, p)
	if err != nil {
		return nil, err
	}
	return broken{lock, f}, nil
}

func (f *faults) CreateMarker(name string) (bool, error) {
	if hook := f.marking; hook != nil {
		f.marking = nil
		hook(name)
	}
	return f.Repo.CreateMarker(name)
}

func (f *faults) SyncDirectory() error {
	if f.sync != nil {
		return f.sync
	}
	return f.Repo.SyncDirectory()
}

func (f *faults) DeleteMarker(name string) error {
	if f.unmark != nil {
		return f.unmark
	}
	return f.Repo.DeleteMarker(name)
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
	return at(t, root)
}

// at is one more owner of a root.
func at(t *testing.T, root string) (*Capability, *faults, string) {
	t.Helper()
	history, err := fencerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	real, err := lifecyclerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	faulty := &faults{Repo: real}
	s, err := New(faulty, fencecap.New(history, time.Now))
	if err != nil {
		t.Fatal(err)
	}
	return s, faulty, root
}

// current is the revision an asker that is up to date carries.
func current(s *Capability) connector.StartRevision {
	revision := connector.StartRevision{Lifetime: s.id}
	s.with(func(state *lifecycle.State) { revision.Stop = state.Stops() })
	return revision
}

// within ends after patience: what a wait for the members is bounded by.
func within(t *testing.T, patience time.Duration) context.Context {
	t.Helper()
	bounded, cancel := context.WithTimeout(ctx, patience)
	t.Cleanup(cancel)
	return bounded
}

func prepare(s *Capability, digest string) error {
	return s.Prepare(ctx, capabilityport.LifecyclePrepareParams{
		Digest: digest,
		Seen:   current(s),
	})
}

func confirm(s *Capability, wait time.Duration) error {
	bounded := ctx
	if wait > 0 {
		var cancel context.CancelFunc
		bounded, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	return s.ConfirmStop(bounded, current(s))
}

func join(t *testing.T, s *Capability, digest string) *member {
	t.Helper()
	joined, err := s.Join(ctx, digest)
	if err != nil {
		t.Fatal(err)
	}
	return joined.(*member)
}

func observe(t *testing.T, s *Capability) capabilityport.LaunchState {
	t.Helper()
	result, err := s.Observe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func stop(t *testing.T, s *Capability) {
	t.Helper()
	if _, err := s.BeginStop(ctx); err != nil {
		t.Fatal(err)
	}
}

func (noIdentity) NewIdentity() (string, error) { return "", fs.ErrPermission }

func freshStart(s *Capability) error {
	return s.Begin(ctx, true, false, func(context.Context) error { return nil }, nil)
}

// TestMain also runs the test binary as a Computer MCP process: it joins the
// prepared contract and lives until it is killed. It keeps no reference to its
// membership and collects garbage, as a caller that dropped it would.
func TestMain(m *testing.M) {
	root := os.Getenv("LIFETIME_MEMBER_ROOT")
	if root == "" {
		os.Exit(m.Run())
	}
	if code := serve(root, os.Getenv("LIFETIME_MEMBER_LEAVE") != ""); code != 0 {
		os.Exit(code)
	}
	collect()
	_, _ = os.Stdout.WriteString("joined\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// serve joins, and may fail to leave. It returns nothing that holds the member.
func serve(root string, leave bool) int {
	history, err := fencerepo.New(root)
	if err != nil {
		return 2
	}
	markerRepo, err := lifecyclerepo.New(root)
	if err != nil {
		return 2
	}
	faulty := &faults{Repo: markerRepo}
	s, err := New(faulty, fencecap.New(history, time.Now))
	if err != nil {
		return 3
	}
	joined, err := s.Join(ctx, a)
	if err != nil {
		return 4
	}
	if leave {
		faulty.unmark = errDisk
		if err := s.Leave(ctx, capabilityport.LeaveParams{
			Member:            joined,
			EffectsUnresolved: false,
		}); err == nil {
			return 5
		}
	}
	return 0
}

// collect runs the collector and lets what it queued run.
func collect() {
	for range 2 {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
	}
}

// process starts another member of the root and returns how to kill it.
func process(t *testing.T, root string, environment ...string) (kill func()) {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(append(os.Environ(), "LIFETIME_MEMBER_ROOT="+root), environment...)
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
	kill = sync.OnceFunc(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
		_ = input.Close()
	})
	t.Cleanup(kill)
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "joined\n" {
		t.Fatal(line, err)
	}
	return kill
}

func beginOf(s *Capability, ctx context.Context, fresh, drained bool, start func(context.Context) error) error {
	return s.Begin(ctx, fresh, drained, start, nil)
}
