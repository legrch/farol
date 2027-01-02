package session

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/fake"
)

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

type publicationGate struct {
	mu      sync.Mutex
	waiting chan struct{}
	calls   *calls
}

func (g *publicationGate) HoldPublication(run func() error) error {
	if !g.mu.TryLock() {
		g.waiting <- struct{}{}
		g.mu.Lock()
	}
	defer g.mu.Unlock()
	g.calls.add("gate")
	defer g.calls.add("gate free")
	return run()
}

func (g *publicationGate) HoldWithdrawal(ctx context.Context, run func(context.Context) error) error {
	return g.HoldPublication(func() error { return run(context.WithoutCancel(ctx)) })
}

type parts struct {
	name string
}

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

func (r *rootDouble) DetachRenewal(a parts) {
	r.calls.add("detach %s", a.name)
}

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

func (t *transportDouble) Retire() {
	t.calls.add("transport retire")
}

func (t *transportDouble) PublishLaunch(context.Context, []byte) (*clientport.PublishLaunchResult, error) {
	return nil, workspace.Unavailable()
}

type ownerDouble struct {
	calls      *calls
	onRevoke   func(context.Context) error
	releaseErr error
	confirmErr error
	stopErr    error
}

func (o *ownerDouble) Withdraw(ctx context.Context) error {
	o.calls.add("owner withdraw")
	if o.onRevoke != nil {
		return o.onRevoke(ctx)
	}
	return nil
}

func (o *ownerDouble) WithdrawOriginalStop(ctx context.Context, parent string) error {
	o.calls.add("owner withdraw stop %s", parent)
	if o.onRevoke != nil {
		return o.onRevoke(ctx)
	}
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

func (s *stopDouble) ValidateOriginalStopConnector(_ context.Context, p repoport.ValidateOriginalStopConnectorParams) error {
	s.calls.add("validate stop %s %s %s %s %s", p.ParentID, p.BuildID, p.BackendGeneration, p.RuntimeID, p.ConnectorGeneration)
	return s.validateErr
}

func (s *stopDouble) StopRestricted(context.Context) (bool, error) {
	s.calls.add("stop restricted")
	return s.restricted, s.statusErr
}

type clockDouble struct {
	now time.Time
}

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
	lifetime  context.Context
	service   *Capability[parts]
	binding   identity.Binding
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, nil)
}

func newHarnessWith(t *testing.T, configure func(*Deps[parts])) *harness {
	t.Helper()
	c := &calls{}
	h := &harness{
		t:         t,
		calls:     c,
		admission: fake.NewAdmission(),
		clock:     &clockDouble{now: time.UnixMilli(1900000000000)},
		root:      &rootDouble{calls: c},
		stop:      &stopDouble{calls: c},
		owner:     &ownerDouble{calls: c},
		binding: identity.Binding{
			BuildID:             "build",
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: "7",
		},
	}
	h.transport = &transportDouble{
		calls: c,
		endpoint: connector.Endpoint{
			Binding:    h.binding,
			SocketPath: "/fixture.sock",
			Token:      "token",
		},
	}
	h.ports = newOpenPorts(c, h.clock.now)
	h.observer = &observerDouble{
		calls:     c,
		admission: h.admission,
	}
	lifetime, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.lifetime = lifetime
	var err error
	deps := h.dependencies(lifetime, cancel)
	if configure != nil {
		configure(&deps)
	}
	h.service, err = New(deps)
	if err != nil {
		t.Fatal(err)
	}
	h.ports.service = h.service
	return h
}

// dependencies are the harness's complete ports.
func (h *harness) dependencies(lifetime context.Context, cancel context.CancelFunc) Deps[parts] {
	return Deps[parts]{
		Client:       identity.ChatGPT,
		Lifetime:     lifetime,
		Cancel:       cancelStub(cancel),
		Admission:    h.admission,
		Clock:        h.clock,
		Timers:       h.ports.timers,
		Root:         h.root,
		OriginalStop: h.stop,
		Restriction:  h.stop,
		Settings:     h.ports,
		Gate:         h.ports,
		Home:         h.ports,
		IDs:          h.ports,
		Codec:        h.ports,
		Parts:        h.ports,
		Journal:      h.ports,
		Observer:     h.observer,
	}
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
	if err := h.service.enter(context.Background()); err != nil {
		h.t.Fatal(err)
	}
	defer h.service.admission.Leave()
	slot := h.service.install(slotSpec[parts]{
		Guard: guardDouble{h.calls},
		Host: connector.Host{
			Client:    h.service.client,
			RuntimeID: h.binding.RuntimeID,
		},
		Publication: identity.Publication{
			Fence:      "1",
			Generation: "3",
		},
		Owner:      h.owner,
		Attachment: parts{name},
	})
	slot.transport = h.transport
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	slot.startupUncertain = false
	slot.participant = &participant{
		Client:     slot.host.Client,
		Approval:   h.ports.approval.Clone(),
		Generation: h.binding.ConnectorGeneration,
		Seal:       sealOf("participant-" + name),
	}
	h.service.runRenewal(slot, renewal)
	return slot
}

// closed is what one Close answered.
type closeResult struct {
	Recovery string
}

func (h *harness) close(operation string, change func(*connector.CloseCommand)) (*closeResult, error) {
	cmd := connector.CloseCommand{
		OperationID: operation,
		Binding:     h.binding,
		Ordinary:    true,
		OwnerID:     "owner",
		ComputerID:  "computer",
	}
	acknowledge := func(recovery string) (string, error) {
		h.calls.add("acknowledge %s", recovery)
		return "digest-" + operation, nil
	}
	if change != nil {
		change(&cmd)
	}
	recovery, err := h.service.Close(context.Background(), capabilityport.StartSessionsCloseParams{
		Command:     cmd,
		Acknowledge: acknowledge,
	})
	if err != nil {
		return nil, err
	}
	return &closeResult{Recovery: recovery}, nil
}

func localSession(d *Deps[parts]) {
	d.Client = identity.ClaudeLocal
	d.OriginalStop = nil
}

func TestNewRefusesInvalidClientsAndLocalOriginalStop(t *testing.T) {
	h := newHarness(t)
	d := h.dependencies(h.lifetime, func() {})
	d.Client = identity.ClaudeLocal
	if service, err := New(d); service != nil || !errors.Is(err, errDependencies) {
		t.Fatal("accepted local client with original Stop validation", err)
	}
	d.OriginalStop = nil
	for _, id := range []identity.Client{"", "unknown"} {
		d.Client = id
		if service, err := New(d); service != nil || !errors.Is(err, errDependencies) {
			t.Fatal("accepted invalid client", id, err)
		}
	}
	requireCalls(t, h.calls.take())
}

func TestNewRefusesMissingDependencies(t *testing.T) {
	h := newHarness(t)
	complete := h.dependencies(h.lifetime, func() {})
	complete.OriginalStop, complete.Restriction = nil, nil
	if _, err := New(complete); err != nil {
		t.Fatal("optional stop ports are not required", err)
	}
	for name, clear := range map[string]func(*Deps[parts]){
		"lifetime":  func(d *Deps[parts]) { d.Lifetime = nil },
		"cancel":    func(d *Deps[parts]) { d.Cancel = nil },
		"admission": func(d *Deps[parts]) { d.Admission = nil },
		"clock":     func(d *Deps[parts]) { d.Clock = nil },
		"root":      func(d *Deps[parts]) { d.Root = nil },

		"timers":   func(d *Deps[parts]) { d.Timers = nil },
		"settings": func(d *Deps[parts]) { d.Settings = nil },
		"gate":     func(d *Deps[parts]) { d.Gate = nil },
		"home":     func(d *Deps[parts]) { d.Home = nil },
		"ids":      func(d *Deps[parts]) { d.IDs = nil },
		"codec":    func(d *Deps[parts]) { d.Codec = nil },
		"parts":    func(d *Deps[parts]) { d.Parts = nil },
		"journal":  func(d *Deps[parts]) { d.Journal = nil },
		"observer": func(d *Deps[parts]) { d.Observer = nil },
	} {
		d := complete
		clear(&d)
		if s, err := New(d); !errors.Is(err, errDependencies) || s != nil {
			t.Fatal(name, "accepted", err)
		}
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	complete.Lifetime = ended
	if s, err := New(complete); !errors.As(err, new(*domain.WorkspaceFailure)) || s != nil {
		t.Fatal("ended lifetime accepted", err)
	}
}

type guardDouble struct {
	calls *calls
}

func TestAnOperationRefusesAWaiterWhoseContextEndsWithTheServiceRefusal(t *testing.T) {
	h := newHarness(t)
	h.admission.Hold()
	waiting, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.service.CurrentStopBinding(waiting)
		done <- err
	}()
	bound, release := context.WithTimeout(context.Background(), wait)
	defer release()
	if err := h.admission.AwaitWaiting(bound, 1); err != nil {
		t.Fatal("the operation did not wait for the held admission", err)
	}
	stop()
	if err := <-done; !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("cancelled waiter", err)
	}
	h.admission.Release()
	if enters, leaves := h.admission.Counts(); enters != 0 || leaves != 0 {
		t.Fatal("a refused waiter took the admission", enters, leaves)
	}
}

func TestEnterRefusesAnEndedContext(t *testing.T) {
	h := newHarness(t)
	var nilCtx context.Context
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{
		"nil":       nilCtx,
		"cancelled": cancelled,
	} {
		if err := h.service.enter(ctx); !errors.As(err, new(*domain.WorkspaceFailure)) {
			t.Fatal(name, "context was not refused with the Service's refusal", err)
		}
	}
	if err := h.service.enter(context.Background()); err != nil {
		t.Fatal("a refused enter took the admission", err)
	}
	h.service.admission.Leave()
	if enters, leaves := h.admission.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("a refused enter took the admission", enters, leaves)
	}
}

func TestEnterExcludesTheAdmission(t *testing.T) {
	h := newHarness(t)
	if err := h.service.enter(context.Background()); err != nil {
		t.Fatal(err)
	}
	waiting, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if err := h.service.enter(waiting); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("a second enter passed the held admission", err)
	}
	h.service.admission.Leave()
	if err := h.service.enter(context.Background()); err != nil {
		t.Fatal("the admission was not freed by the leave", err)
	}
	h.service.admission.Leave()
}

// Every entry point waits for the one injected admission and releases it.
func TestEveryOperationWaitsForTheOneAdmission(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.calls.take()
	operations := map[string]func() error{
		"close": func() error { _, err := h.close("close", nil); return err },
		"stop binding": func() error {
			_, err := h.service.CurrentStopBinding(context.Background())
			return err
		},
		"verify close": func() error {
			return h.service.VerifyOriginalClose(context.Background(), capabilityport.OriginalClose{})
		},
		"hold": func() error {
			err := h.service.enter(context.Background())
			if err == nil {
				h.service.admission.Leave()
			}
			return err
		},
	}
	for _, name := range []string{"stop binding", "verify close", "hold", "close"} {
		h.admission.Hold()
		done := make(chan error, 1)
		go func() { done <- operations[name]() }()
		bound, cancel := context.WithTimeout(context.Background(), wait)
		if err := h.admission.AwaitWaiting(bound, 1); err != nil {
			cancel()
			h.admission.Release()
			t.Fatalf("%s did not wait for the held admission: %v", name, err)
		}
		cancel()
		select {
		case err := <-done:
			t.Fatalf("%s passed the held admission: %v", name, err)
		default:
		}
		if got := h.calls.take(); len(got) != 0 {
			t.Fatalf("%s acted while waiting: %v", name, got)
		}
		h.admission.Release()
		<-done
	}
	if enters, leaves := h.admission.Counts(); enters != leaves || enters != 5 {
		t.Fatal("admission not released exactly once per entry", enters, leaves)
	}
}

func requireCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func sealOf(id string) authority.Participant {
	return authority.Participant{ParticipantID: id}
}

// observerDouble is the slot owner's observations. A call is logged with a
// trailing "*" while the connector admission is held.
type observerDouble struct {
	calls     *calls
	admission *fake.Admission

	health     *clientport.ConnectorHealth
	stopped    *clientport.ConnectorHealth
	polling    *clientport.ConnectorPolling
	healthErr  error
	stoppedErr error
	pollingErr error
	onStopped  func()
	onPolling  func()

	healthQuery     clientport.ConnectorHealthObservation
	stoppedInstance string
	pollingQuery    clientport.ConnectorPollingObservation
}

func (o *observerDouble) step(format string, args ...any) {
	if enters, leaves := o.admission.Counts(); enters > leaves {
		format += "*"
	}
	o.calls.add(format, args...)
}

func millis(v uint64) *uint64 {
	return &v
}

func (o *observerDouble) ObserveHealth(_ context.Context, params clientport.ObserveHealthParams[parts]) (*clientport.ConnectorHealth, error) {
	a := params.Attachment
	q := params.Observation

	o.step("observe health %s", a.name)
	o.healthQuery = q
	if o.healthErr != nil {
		return nil, o.healthErr
	}
	if o.health != nil {
		return o.health, nil
	}
	return &clientport.ConnectorHealth{
		State:                      "recent_transport",
		Reason:                     "recent_poll_success",
		LocalReady:                 true,
		ObservedAtMillis:           millis(10),
		ValidUntilMillis:           millis(20),
		LastPollSuccessMillis:      millis(30),
		LastResponseAcceptedMillis: millis(40),
		NextRetryMillis:            millis(50),
	}, nil
}
func (o *observerDouble) ObserveOwnerStoppedHealth(_ context.Context, params clientport.ObserveOwnerStoppedHealthParams[parts]) (*clientport.ConnectorHealth, error) {
	a := params.Attachment
	expected := params.ExpectedInstanceID

	o.step("observe stopped %s", a.name)
	o.stoppedInstance = expected
	if o.onStopped != nil {
		o.onStopped()
	}
	if o.stoppedErr != nil {
		return nil, o.stoppedErr
	}
	if o.stopped != nil {
		return o.stopped, nil
	}
	return &clientport.ConnectorHealth{
		State:            "stopped",
		Reason:           "owner_stopped",
		ObservedAtMillis: millis(10),
		ValidUntilMillis: millis(20),
	}, nil
}
func (o *observerDouble) ObservePolling(_ context.Context, params clientport.ObservePollingParams[parts]) (*clientport.ConnectorPolling, error) {
	a := params.Attachment
	q := params.Observation

	o.step("observe polling %s", a.name)
	o.pollingQuery = q
	if o.onPolling != nil {
		o.onPolling()
	}
	if o.pollingErr != nil {
		return nil, o.pollingErr
	}
	if o.polling != nil {
		return o.polling, nil
	}
	return &clientport.ConnectorPolling{
		State:            "recent",
		ObservedAtMillis: 7,
		Cycles:           millis(1),
		Errors:           millis(2),
		AgeSeconds:       millis(3),
	}, nil
}

func (h *harness) requireAdmissionFree() {
	h.t.Helper()
	if enters, leaves := h.admission.Counts(); enters != leaves {
		h.t.Fatal("the admission was kept", enters, leaves)
	}
}

// observeState is everything an observation could touch.
type observedState struct {
	current      *Slot[parts]
	closing      bool
	uncertain    bool
	closed       closedSlot[parts]
	hasClosed    bool
	hasRetained  bool
	opens        int
	digest       string
	closedParent string
	operation    string
}

func (h *harness) state() observedState {
	state := observedState{
		current:      h.service.current,
		opens:        len(h.service.recentOpens),
		digest:       h.service.closedDigest,
		closedParent: h.service.closedParentID,
		operation:    h.service.closedOperationID,
		hasRetained:  h.service.retained != nil,
	}
	if slot := state.current; slot != nil {
		state.closing, state.uncertain = slot.Closing(), slot.startupUncertain
	}
	if closed := h.service.closed; closed != nil {
		state.closed, state.hasClosed = *closed, true
	}
	return state
}

// Close and Shutdown with a renewal in flight cancel it and return only after
// it returned; the endpoint is closed after that join.
func TestCloseAndShutdownJoinARenewalInFlight(t *testing.T) {
	for _, path := range []string{"close", "shutdown"} {
		t.Run(path, func(t *testing.T) {
			h := newHarness(t)
			cancelled, release := make(chan struct{}), make(chan struct{})
			h.ports.onRenew = func(ctx context.Context) {
				<-ctx.Done()
				close(cancelled)
				<-release
				h.calls.add("renew returned")
			}
			opened, err := h.openWith(h.openCommand("open"))
			if err != nil {
				t.Fatal(err)
			}
			if !h.ports.timers.Fire(0, time.UnixMilli(1)) {
				t.Fatal("tick not delivered")
			}
			<-h.ports.renewed
			h.calls.take()
			done := make(chan error, 1)
			go func() {
				if path == "shutdown" {
					done <- h.service.Shutdown(context.Background())
					return
				}
				_, err := h.close("close", func(c *connector.CloseCommand) { c.Binding = opened.Opened.Endpoint.Binding })
				done <- err
			}()
			select {
			case <-cancelled:
			case <-time.After(wait):
				t.Fatal("the renewal in flight was not cancelled")
			}
			select {
			case err := <-done:
				t.Fatal("returned before the renewal join", err)
			case <-time.After(20 * time.Millisecond):
			}
			close(release)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(wait):
				t.Fatal("did not return after the renewal")
			}
			log := h.calls.take()
			if joined, closed := slices.Index(log, "renew returned"), slices.Index(log, "transport close"); joined < 0 || closed < joined {
				t.Fatal("endpoint closed before the renewal join", log)
			}
		})
	}
}

func TestHostReadsTheRootWhenCalled(t *testing.T) {
	owner := "early"
	named := Host{
		BuildID: "build",
		Root: testPublicationIdentity(func() authority.PublicationIdentity {
			return authority.PublicationIdentity{
				ProfileID:         "profile",
				BackendGeneration: "backend",
				OwnerID:           owner,
				ComputerID:        "computer",
			}
		}),
	}
	owner = "owner"
	want := clientport.ConnectorIdentity{
		BuildID:           "build",
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		ComputerID:        "computer",
	}
	if got := named.Identity(); got != want {
		t.Fatal(got)
	}
}

// closeForRecovery leaves an owner-stop closed origin with a ledger, as an
// owner Stop Close does.
func (h *harness) closeForRecovery() {
	h.t.Helper()
	h.open("first")
	if _, err := h.close("stop", func(c *connector.CloseCommand) {
		c.Ordinary, c.OwnerStop = false, true
	}); err != nil {
		h.t.Fatal(err)
	}
	if closed := h.service.closed; closed == nil || !closed.ownerStopped {
		h.t.Fatal("no closed origin")
	}
	h.calls.take()
}

func (h *harness) recoveryCommand() connector.OpenCommand {
	cmd := h.openCommand("recover")
	cmd.Publication = h.closedPublication()
	cmd.RuntimeID = "recovered"
	from := h.binding
	cmd.RecoveryFrom = &from
	return cmd
}

func (h *harness) closedPublication() identity.Publication {
	if h.service.closed == nil {
		return identity.Publication{Fence: "1"}
	}
	return h.service.closed.publication
}

type cancelStub context.CancelFunc

func (f cancelStub) CancelLifetime() {
	f()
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

type currentClockStub func() clock.Clock

func (f currentClockStub) CurrentClock() clock.Clock {
	return f()
}

func matchesRefusal(err, want error) bool {
	if errors.Is(err, want) {
		return true
	}
	var got *domain.WorkspaceFailure
	return errors.As(err, &got) && reflect.DeepEqual(got, want)
}
