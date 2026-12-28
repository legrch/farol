//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	fence "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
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

func (a *admitted) Release() error {
	a.once.Do(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.given++
	})
	return a.release
}

// balanced requires n admissions, each given up.
func (o *open) balanced(t *testing.T, n int) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.admitted != n || o.given != n {
		t.Fatal("admitted and given up", o.admitted, o.given, "want", n)
	}
}

// membership is one connection to a prepared launch root, with its fence and
// its timers in the hands of the test.
type membership struct {
	*Connection
	owner  *Service
	files  *faults
	fence  *open
	timers *fake.Timers
	root   string
}

func connected(t *testing.T) membership {
	t.Helper()
	s, repo, root := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	m := membership{owner: s, files: repo, fence: &open{}, timers: &fake.Timers{}, root: root}
	m.Connection = Connect(s, ConnectionDependencies{Gate: &sync.Mutex{}, Fence: m.fence, Timers: m.timers})
	t.Cleanup(m.End)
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

func depart(c *Connection) error {
	_, err := c.Depart(ctx, DepartCommand{})
	return err
}

func TestAConnectionIsAMemberOnce(t *testing.T) {
	m := connected(t)
	if err := depart(m.Connection); !errors.Is(err, domain.ErrUnjoined) {
		t.Fatal(err)
	}
	// A refused join leaves it free to join.
	if _, err := m.Admit(ctx, AdmitCommand{Digest: b}); !errors.Is(err, domain.ErrPrepared) {
		t.Fatal(err)
	}
	for _, want := range []error{nil, domain.ErrJoined} {
		if _, err := m.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	for _, want := range []error{nil, domain.ErrUnjoined} {
		if err := depart(m.Connection); !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	if _, err := m.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, domain.ErrJoined) {
		t.Fatal(err)
	}
}

func TestAMemberDoesNotLeaveUnderItsOwnCalls(t *testing.T) {
	for _, class := range []Class{Working, Recording, Changing, Searching, Settling} {
		m := joined(t)
		_, err := m.Serve(ctx, ServeCommand{Class: class, Run: func(context.Context, Under) {
			if err := depart(m.Connection); !errors.Is(err, domain.ErrBusy) {
				t.Error(class, err)
			}
		}})
		if err := errors.Join(err, depart(m.Connection)); err != nil {
			t.Fatal(class, err)
		}
	}
}

// An ended connection gives the lifetime up, and one that did not leave keeps
// its marker as history.
func TestAnEndedConnectionIsNoMember(t *testing.T) {
	connected(t).End()
	m := joined(t)
	stop(t, m.owner)
	if err := confirm(m.owner, 20*time.Millisecond); !errors.Is(err, domain.ErrMember) {
		t.Fatal(err)
	}
	m.End()
	if err := confirm(m.owner, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	entries, err := m.files.Entries()
	if err != nil {
		t.Fatal(err)
	}
	if members, err := domain.Members(entries); err != nil || len(members) != 1 {
		t.Fatal(members, err)
	}
	if _, err := m.Serve(ctx, ServeCommand{Class: Recording}); !errors.Is(err, domain.ErrUnjoined) {
		t.Fatal(err)
	}
}

func TestALaunchWithoutARootAdmitsNobody(t *testing.T) {
	c := Connect(nil, ConnectionDependencies{Gate: &sync.Mutex{}})
	if _, err := c.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, domain.ErrAbsent) {
		t.Fatal(err)
	}
	if _, err := c.Serve(ctx, ServeCommand{}); !errors.Is(err, domain.ErrUnjoined) {
		t.Fatal(err)
	}
	if _, err := c.Watch(ctx, WatchQuery{}); !errors.Is(err, domain.ErrUnjoined) {
		t.Fatal(err)
	}
	c.End()
}

// other is one more owner of the root, whose Stop is only its marker.
func (m membership) other(t *testing.T) *Service {
	t.Helper()
	store, err := files.New(m.root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(m.files, fence.Borrow(fence.New(store, time.Now)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}
