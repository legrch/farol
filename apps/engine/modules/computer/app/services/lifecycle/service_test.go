//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/pkg/fake"
)

// open is an execution fence that admits everything, and counts what it admitted
// and what was given up.
type open struct {
	mu              sync.Mutex
	admitted, given int
	// admitting runs before an admission, and release is how each is given up.
	admitting func()
	release   error
	// refusal, where set, is the answer of an admission.
	refusal error
	// giveWay is what the last admission was told.
	giveWay func(error)
}

type admitted struct {
	*open
	once sync.Once
}

func (a *admitted) Release() error {
	a.once.Do(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.given++
	})
	return a.release
}

// membership is one connection to a prepared launch root, with its fence and
// its timers in the hands of the test.
type membership struct {
	*Service
	owner  *lifecycle.Capability
	files  *lifecyclerepo.Repo
	fence  *open
	timers *fake.Timers
	root   string
}

var (
	ctx     = context.Background()
	a       = strings.Repeat("a", 64)
	b       = strings.Repeat("b", 64)
	errDisk = errors.New("disk")
)

// fixture is one owner of a new launch root, and its markers.
func fixture(t *testing.T) (*lifecycle.Capability, *lifecyclerepo.Repo, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	history, err := fencerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	markerRepo, err := lifecyclerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := lifecycle.New(markerRepo, fence.New(history, time.Now))
	if err != nil {
		t.Fatal(err)
	}
	return s, markerRepo, root
}

func current(t *testing.T, s *lifecycle.Capability) connector.StartRevision {
	t.Helper()
	revision, err := s.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func prepare(t *testing.T, s *lifecycle.Capability) error {
	t.Helper()
	return s.Prepare(ctx, a, current(t, s))
}

// confirm confirms the newest Stop; wait, where set, bounds the wait for the
// members.
func confirm(t *testing.T, s *lifecycle.Capability, wait time.Duration) error {
	t.Helper()
	bounded := ctx
	if wait > 0 {
		var cancel context.CancelFunc
		bounded, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	return s.ConfirmStop(bounded, current(t, s))
}

func stop(t *testing.T, s *lifecycle.Capability) {
	t.Helper()
	if _, err := s.BeginStop(ctx); err != nil {
		t.Fatal(err)
	}
}

func connected(t *testing.T) membership {
	t.Helper()
	s, store, root := fixture(t)
	if err := prepare(t, s); err != nil {
		t.Fatal(err)
	}
	m := membership{owner: s, files: store, fence: &open{}, timers: &fake.Timers{}, root: root}
	m.Service = New(Dependencies{Gate: &sync.Mutex{}, Root: s, Fence: m.fence, Timers: m.timers})
	t.Cleanup(func() { end(t, m.Service) })
	return m
}

func joined(t *testing.T) membership {
	t.Helper()
	m := connected(t)
	if _, err := m.Admit(ctx, AdmitCommand{Digest: a}); err != nil {
		t.Fatal(err)
	}
	return m
}

func depart(c *Service) error {
	_, err := c.Depart(ctx, DepartCommand{})
	return err
}

// other is one more owner of the root, whose Stop is only its marker.
func (m membership) other(t *testing.T) *lifecycle.Capability {
	t.Helper()
	store, err := fencerepo.New(m.root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := lifecycle.New(m.files, fence.New(store, time.Now))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// unread is a lifetime whose markers cannot be read.
type unread struct{ capability.LaunchRoot }

func (unread) Observe(context.Context) (capability.LaunchState, error) {
	return capability.LaunchState{}, errDisk
}

// looks tells of every finished look at the lifetime.
type looks struct {
	capability.LaunchRoot
	done chan struct{}
}

func (l looks) Observe(ctx context.Context) (capability.LaunchState, error) {
	defer func() { l.done <- struct{}{} }()
	return l.LaunchRoot.Observe(ctx)
}

// looking tells the test of the looks of this connection from here on.
func (m membership) looking() chan struct{} {
	done := make(chan struct{}, 64)
	m.deps.Root = looks{m.owner, done}
	return done
}

func (m membership) looked(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody looked for a Stop")
	}
}

// fire delivers the i-th timer once it was asked for.
func (m membership) fire(t *testing.T, i int) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); !m.timers.Fire(i, time.Time{}); time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the timer was not asked for", i)
		}
	}
}

func (o *open) Admit(_ context.Context, giveWay func(error)) (repo.FenceLock, error) {
	if o.admitting != nil {
		o.admitting()
	}
	if o.refusal != nil {
		return nil, o.refusal
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.admitted++
	o.giveWay = giveWay
	return &admitted{open: o}, nil
}

// Serve runs one call of the member.
func (m membership) Serve(ctx context.Context, class Class, saysOutcome bool, run func(context.Context, Under)) error {
	_, err := For(m.Service, run).Serve(ctx, ServeCommand{Class: class, SaysOutcome: saysOutcome})
	return err
}

func end(t *testing.T, c *Service) {
	t.Helper()
	if _, err := c.End(ctx, EndCommand{}); err != nil {
		t.Error(err)
	}
}
