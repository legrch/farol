//go:build darwin || linux

package lifecycle

import (
	"errors"
	"sync"
	"testing"
	"time"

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
