package root

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// methods stands for the socket methods of a slot, which the root only carries.
type methods = []string

// gate counts how often it was locked.
type gate struct {
	locked int
}

func (g *gate) Lock() {
	g.locked++
}
func (g *gate) TryLock() bool {
	g.locked++
	return true
}
func (g *gate) Unlock()  {}
func (g *gate) RLock()   {}
func (g *gate) RUnlock() {}

type testClock struct{}

func (testClock) Now() time.Time {
	return time.UnixMilli(1000)
}

// journal records what the root asks of it.
type journal struct {
	capabilityport.ConnectorJournal
	withdrawn []string
	read      []string
	err       error
}

func (j *journal) WithdrawConnector(_ context.Context, id string) error {
	j.withdrawn = append(j.withdrawn, id)
	return j.err
}

func (j *journal) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	j.read = append(j.read, id)
	return inspect(authority.Snapshot{})
}

// fixture is a root over fakes. The gates it makes are kept in their order.
type fixture struct {
	publications *publicationcap.Capability
	journal      *journal
	gates        []*gate
	writer       writecap.Writer
}

type store struct {
	repoport.Publications
}

type codec struct{}

func (codec) ApprovalDigest(authority.Approval) (string, error) {
	return "digest", nil
}

type timers struct{}

func (timers) Timer(time.Duration) (<-chan time.Time, func() bool) {
	return nil, func() bool { return true }
}

func (timers) Ticker(time.Duration) (<-chan time.Time, func()) {
	return nil, func() {}
}

// publications is a root's publication state with nothing published.
func publications(t *testing.T) *publicationcap.Capability {
	t.Helper()
	s, err := publicationcap.New(publicationcap.Deps{
		Effects:    &gate{},
		Projection: &gate{},
		Fence:      &gate{},
		State:      &gate{},
		Claims: claimsStub(func(publicationcap.Gate, func() bool) (func(string) error, error) {
			return func(string) error { return nil }, nil
		}),
		Store:    store{},
		Codec:    codec{},
		Identity: testPublicationIdentity(func() authority.PublicationIdentity { return authority.PublicationIdentity{} }),
		Clock:    currentClockStub(func() clock.Clock { return testClock{} }),
		Timers:   timers{},
		IDs:      testIDs(func() (string, error) { return "id", nil }),
		Native:   testNative(func() bool { return true }),
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{
		publications: publications(t),
		journal:      &journal{},
	}
}

func (f *fixture) dependencies() Deps[methods] {
	return Deps[methods]{
		Publications: f.publications,
		Lifetime:     context.Background(),
		Journal:      connectorJournalStub(func() capabilityport.ConnectorJournal { return f.journal }),
		Clock:        currentClockStub(func() clock.Clock { return testClock{} }),
		Edits:        writerStub(func() writecap.Writer { return f.writer }),
		Gate: testGates(func() publicationcap.Gate {
			g := &gate{}
			f.gates = append(f.gates, g)
			return g
		}),
		Deadlines: systemclock.System{},
	}
}

func TestNewAsksNothingOfItsDependencies(t *testing.T) {
	c := New(Deps[methods]{})
	parts := New(newFixture(t).dependencies()).Guard(capabilityport.GuardParams{
		Host:        connector.Host{},
		Publication: identity.Publication{},
		Fence:       1,
	}).Attachment
	if c == nil || parts.Owner != nil || parts.Route != nil || parts.Methods != nil || parts.Built != nil || parts.Renewal != nil {
		t.Fatal("parts written before their port", parts)
	}
}

type currentClockStub func() clock.Clock

func (f currentClockStub) CurrentClock() clock.Clock {
	return f()
}

type consumeStub func(id string) error

func (f consumeStub) Consume(id string) error {
	return f(id)
}

type connectorJournalStub func() capabilityport.ConnectorJournal

func (f connectorJournalStub) ConnectorJournal() capabilityport.ConnectorJournal {
	return f()
}

type writerStub func() writecap.Writer

func (f writerStub) WriterName() writecap.Writer {
	return f()
}

type claimsStub func(publicationcap.Gate, func() bool) (func(string) error, error)

func (f claimsStub) BuildClaims(p capabilityport.ClaimsParams) (capabilityport.Operations, error) {
	claim, err := f(p.State.(publicationcap.Gate), p.Root.Unknown)
	if claim == nil {
		return nil, err
	}
	return publicationClaim(claim), err
}

type publicationClaim func(string) error

func (f publicationClaim) Consume(op string) error {
	return f(op)
}

type testPublicationIdentity func() authority.PublicationIdentity

func (f testPublicationIdentity) PublicationIdentity() authority.PublicationIdentity {
	return f()
}

type testNative func() bool

func (f testNative) HasNative() bool {
	return f()
}

type testIDs func() (string, error)

func (f testIDs) NewID() (string, error) {
	return f()
}

type testGates func() publicationcap.Gate

func (f testGates) NewGuard() capabilityport.PublicationLock {
	return f()
}

type testSessions func() *sessioncap.Capability[*Parts[methods]]

func (f testSessions) Sessions() *sessioncap.Capability[*Parts[methods]] {
	return f()
}

type cancelStub context.CancelFunc

func (f cancelStub) CancelLifetime() {
	f()
}

type deadlineStub func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc)

func (f deadlineStub) WithTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, d)
}

func (deadlineStub) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}
