package root

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// methods stands for the socket methods of a slot, which the root only carries.
type methods = []string

// gate counts how often it was locked.
type gate struct{ locked int }

func (g *gate) Lock()         { g.locked++ }
func (g *gate) TryLock() bool { g.locked++; return true }
func (g *gate) Unlock()       {}
func (g *gate) RLock()        {}
func (g *gate) RUnlock()      {}

type clock struct{}

func (clock) Now() time.Time { return time.UnixMilli(1000) }

// journal records what the root asks of it.
type journal struct {
	repo.ConnectorJournal
	withdrawn, read []string
	err             error
}

func (j *journal) WithdrawConnector(_ context.Context, id string) error {
	j.withdrawn = append(j.withdrawn, id)
	return j.err
}

func (j *journal) WithSnapshot(_ context.Context, id string, inspect func(port.AccessSnapshot) error) error {
	j.read = append(j.read, id)
	return inspect(port.AccessSnapshot{})
}

// fixture is a root over fakes. The gates it makes are kept in their order.
type fixture struct {
	publications *publication.Capability
	journal      *journal
	gates        []*gate
	writer       writecap.Writer
}

type store struct{ repo.PublicationStore }

type codec struct{}

func (codec) ApprovalDigest(authority.Approval) (string, error) { return "digest", nil }

type timers struct{}

func (timers) Timer(time.Duration) (<-chan time.Time, func() bool) {
	return nil, func() bool { return true }
}

func (timers) Ticker(time.Duration) (<-chan time.Time, func()) { return nil, func() {} }

// publications is a root's publication state with nothing published.
func publications(t *testing.T) *publication.Capability {
	t.Helper()
	none := func() error { return nil }
	s, err := publication.New(publication.Dependencies{Effects: &gate{}, Projection: &gate{}, Fence: &gate{}, State: &gate{},
		Claims: func(publication.Gate, func() bool) (func(string) error, error) {
			return func(string) error { return nil }, nil
		},
		Store: store{}, Codec: codec{}, Identity: func() authority.PublicationIdentity { return authority.PublicationIdentity{} },
		Clock: func() port.Clock { return clock{} }, Timers: timers{}, NewID: func() (string, error) { return "id", nil },
		Unavailable: none, PublicationUnknown: none, Native: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{publications: publications(t), journal: &journal{}}
}

func (f *fixture) dependencies() Dependencies[methods] {
	return Dependencies[methods]{Publications: f.publications, Lifetime: context.Background(),
		Journal: func() repo.ConnectorJournal { return f.journal },
		Clock:   func() port.Clock { return clock{} },
		Edits:   func() writecap.Writer { return f.writer },
		Gate: func() publication.Gate {
			g := &gate{}
			f.gates = append(f.gates, g)
			return g
		},
		WithTimeout: context.WithTimeout}
}

func TestNewAsksNothingOfItsDependencies(t *testing.T) {
	c := New(Dependencies[methods]{})
	parts, _ := New(newFixture(t).dependencies()).Guard(connector.Host{}, connectorwire.Publication{}, 1)
	if c == nil || parts.Owner != nil || parts.Route != nil || parts.Methods != nil || parts.Built != nil || parts.Renewal != nil {
		t.Fatal("parts written before their port", parts)
	}
}
