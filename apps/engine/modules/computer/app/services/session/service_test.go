package session

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/pkg/fake"
)

var errUnavailable = errors.New("unavailable")

const wait = 5 * time.Second

// calls records every port call in order; the renewal goroutine writes too.
type calls struct {
	mu  sync.Mutex
	log []string
}

func (c *calls) add(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.log = append(c.log, fmt.Sprintf(format, args...))
}

func (c *calls) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.log
	c.log = nil
	return out
}

type parts struct{ name string }

type rootDouble struct {
	calls       *calls
	claimErr    error
	withdrawErr error
	// onWithdraw is what a revocation does to the journal.
	onWithdraw func()
	// hangs: a revocation ends only with its context.
	hangs bool
}

func (r *rootDouble) Claim(operation string) error {
	r.calls.add("claim %s", operation)
	return r.claimErr
}

func (r *rootDouble) DetachRenewal(a parts) { r.calls.add("detach %s", a.name) }

func (r *rootDouble) WithdrawConnector(ctx context.Context, id string) error {
	r.calls.add("withdraw retained %s", id)
	if r.hangs {
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.onWithdraw != nil {
		r.onWithdraw()
	}
	return r.withdrawErr
}

type transportDouble struct {
	calls    *calls
	endpoint connector.Endpoint
	closeErr error
	// onClose is what happens while a Close is awaited.
	onClose func()
}

func (t *transportDouble) Endpoint() connector.Endpoint { return t.endpoint }

func (t *transportDouble) Retire() { t.calls.add("transport retire") }

func (t *transportDouble) PublishLaunch(context.Context, []byte) (string, string, error) {
	return "", "", errUnavailable
}

type ownerDouble struct {
	calls      *calls
	releaseErr error
	confirmErr error
	stopErr    error
}

func (o *ownerDouble) Withdraw(context.Context) error { o.calls.add("owner withdraw"); return nil }

func (o *ownerDouble) WithdrawOriginalStop(_ context.Context, parent string) error {
	o.calls.add("owner withdraw stop %s", parent)
	return o.stopErr
}

func (o *ownerDouble) Release(context.Context) error {
	o.calls.add("owner release")
	return o.releaseErr
}

func (o *ownerDouble) ConfirmOwnerStop(context.Context) error {
	o.calls.add("owner confirm stop")
	return o.confirmErr
}

type stopDouble struct {
	calls       *calls
	validateErr error
	restricted  bool
	statusErr   error
}

func (s *stopDouble) ValidateOriginalStopConnector(_ context.Context, parent, build, backend, runtime, generation string) error {
	s.calls.add("validate stop %s %s %s %s %s", parent, build, backend, runtime, generation)
	return s.validateErr
}

func (s *stopDouble) StopRestricted(context.Context) (bool, error) {
	s.calls.add("stop restricted")
	return s.restricted, s.statusErr
}

type clockDouble struct{ now time.Time }

func (c *clockDouble) Now() time.Time { return c.now }

type harness struct {
	t         *testing.T
	calls     *calls
	admission *fake.Admission
	clock     *clockDouble
	root      *rootDouble
	stop      *stopDouble
	owner     *ownerDouble
	transport *transportDouble
	ports     *openPorts
	observer  *observerDouble
	digests   *digesterDouble
	lifetime  context.Context
	service   *Service[parts]
	binding   wire.Binding
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	c := &calls{}
	h := &harness{t: t, calls: c, admission: fake.NewAdmission(), clock: &clockDouble{now: time.UnixMilli(1900000000000)},
		root: &rootDouble{calls: c}, stop: &stopDouble{calls: c},
		owner:   &ownerDouble{calls: c},
		binding: wire.Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "7"}}
	h.transport = &transportDouble{calls: c, endpoint: connector.Endpoint{Binding: h.binding, SocketPath: "/fixture.sock", Token: "token"}}
	h.ports = newOpenPorts(c, h.clock.now)
	h.observer = &observerDouble{calls: c, admission: h.admission}
	h.digests = &digesterDouble{}
	lifetime, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.lifetime = lifetime
	var err error
	h.service, err = New(h.dependencies(lifetime, cancel))
	if err != nil {
		t.Fatal(err)
	}
	h.ports.service = h.service
	return h
}

// dependencies are the harness's complete ports.
func (h *harness) dependencies(lifetime context.Context, cancel context.CancelFunc) Dependencies[parts] {
	return Dependencies[parts]{Lifetime: lifetime, Cancel: cancel, Admission: h.admission, Clock: h.clock, Timers: h.ports.timers, Root: h.root,
		OriginalStop: h.stop, Restriction: h.stop, Unavailable: func() error { return errUnavailable },
		Settings: h.ports, Gate: h.ports, Home: h.ports, IDs: h.ports, Codec: h.ports, Parts: h.ports, Journal: h.ports, Observer: h.observer, Digests: h.digests}
}

// copyCurrent returns a distinct slot with the current slot's state, which no
// real sequence reaches.
func (h *harness) copyCurrent() *Slot[parts] {
	copy := *h.service.current
	return &copy
}

// renewal is the current slot's renewal cancel and join, nil before it
// started.
func (h *harness) renewal() (context.CancelFunc, <-chan struct{}) {
	if h.service.current == nil || h.service.current.renewalDone == nil {
		return nil, nil
	}
	return h.service.current.renewalCancel, h.service.current.renewalDone
}

// open installs and starts one slot named name in the state a completed Open
// leaves, with a renewal that records its join.
func (h *harness) open(name string) *Slot[parts] {
	h.t.Helper()
	return h.started(name, func(ctx context.Context) {
		<-ctx.Done()
		h.calls.add("renewal joined")
	})
}

// started installs a started slot under the admission, as Open leaves it,
// with the given renewal.
func (h *harness) started(name string, renewal func(context.Context)) *Slot[parts] {
	h.t.Helper()
	release, err := FixtureOf(h.service).Hold(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	defer release()
	slot := h.service.install(slotSpec[parts]{Guard: guardDouble{h.calls}, Host: connector.Host{RuntimeID: h.binding.RuntimeID},
		Publication: wire.Publication{Fence: "1", Generation: "3"}, Owner: h.owner, ChallengeDigest: "challenge", Attachment: parts{name}})
	slot.transport = h.transport
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	slot.startupUncertain = false
	slot.participant = &Participant{Generation: h.binding.ConnectorGeneration, Seal: sealOf("participant-" + name)}
	h.service.runRenewal(slot, renewal)
	return slot
}

func (h *harness) close(operation string, change func(*CloseCommand)) (*CloseResult, error) {
	cmd := CloseCommand{OperationID: operation, Binding: h.binding, Ordinary: true, OwnerID: "owner", ComputerID: "computer",
		Acknowledge: func(recovery string) (string, error) {
			h.calls.add("acknowledge %s", recovery)
			return "digest-" + operation, nil
		}}
	if change != nil {
		change(&cmd)
	}
	return h.service.Close(context.Background(), cmd)
}

func TestNewRefusesMissingDependencies(t *testing.T) {
	h := newHarness(t)
	complete := h.dependencies(h.lifetime, func() {})
	complete.OriginalStop, complete.Restriction = nil, nil
	if _, err := New(complete); err != nil {
		t.Fatal("optional stop ports are not required", err)
	}
	for name, clear := range map[string]func(*Dependencies[parts]){
		"lifetime":    func(d *Dependencies[parts]) { d.Lifetime = nil },
		"cancel":      func(d *Dependencies[parts]) { d.Cancel = nil },
		"admission":   func(d *Dependencies[parts]) { d.Admission = nil },
		"clock":       func(d *Dependencies[parts]) { d.Clock = nil },
		"root":        func(d *Dependencies[parts]) { d.Root = nil },
		"unavailable": func(d *Dependencies[parts]) { d.Unavailable = nil },
		"timers":      func(d *Dependencies[parts]) { d.Timers = nil },
		"settings":    func(d *Dependencies[parts]) { d.Settings = nil },
		"gate":        func(d *Dependencies[parts]) { d.Gate = nil },
		"home":        func(d *Dependencies[parts]) { d.Home = nil },
		"ids":         func(d *Dependencies[parts]) { d.IDs = nil },
		"codec":       func(d *Dependencies[parts]) { d.Codec = nil },
		"parts":       func(d *Dependencies[parts]) { d.Parts = nil },
		"journal":     func(d *Dependencies[parts]) { d.Journal = nil },
		"observer":    func(d *Dependencies[parts]) { d.Observer = nil },
		"digests":     func(d *Dependencies[parts]) { d.Digests = nil },
	} {
		d := complete
		clear(&d)
		if s, err := New(d); !errors.Is(err, errDependencies) || s != nil {
			t.Fatal(name, "accepted", err)
		}
	}
}
