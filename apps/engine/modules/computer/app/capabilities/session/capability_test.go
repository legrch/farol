package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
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
	lifetime  context.Context
	service   *Capability[parts]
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
		Settings: h.ports, Gate: h.ports, Home: h.ports, IDs: h.ports, Codec: h.ports, Parts: h.ports, Journal: h.ports, Observer: h.observer}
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
	slot := h.service.install(slotSpec[parts]{Guard: guardDouble{h.calls}, Host: connector.Host{RuntimeID: h.binding.RuntimeID},
		Publication: wire.Publication{Fence: "1", Generation: "3"}, Owner: h.owner, Attachment: parts{name}})
	slot.transport = h.transport
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	slot.startupUncertain = false
	slot.participant = &participant{Generation: h.binding.ConnectorGeneration, Seal: sealOf("participant-" + name)}
	h.service.runRenewal(slot, renewal)
	return slot
}

// closed is what one Close answered.
type closeResult struct{ Recovery string }

func (h *harness) close(operation string, change func(*connector.CloseCommand)) (*closeResult, error) {
	cmd := connector.CloseCommand{OperationID: operation, Binding: h.binding, Ordinary: true, OwnerID: "owner", ComputerID: "computer"}
	acknowledge := func(recovery string) (string, error) {
		h.calls.add("acknowledge %s", recovery)
		return "digest-" + operation, nil
	}
	if change != nil {
		change(&cmd)
	}
	recovery, err := h.service.Close(context.Background(), cmd, acknowledge)
	if err != nil {
		return nil, err
	}
	return &closeResult{Recovery: recovery}, nil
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
	} {
		d := complete
		clear(&d)
		if s, err := New(d); !errors.Is(err, errDependencies) || s != nil {
			t.Fatal(name, "accepted", err)
		}
	}
}

type guardDouble struct{ calls *calls }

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
	if err := <-done; !errors.Is(err, errUnavailable) {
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
	for name, ctx := range map[string]context.Context{"nil": nilCtx, "cancelled": cancelled} {
		if err := h.service.enter(ctx); !errors.Is(err, errUnavailable) {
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
	if err := h.service.enter(waiting); !errors.Is(err, errUnavailable) {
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
			return h.service.VerifyOriginalClose(context.Background(), "", "", "", "", "")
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

func sealOf(id string) authority.Participant { return authority.Participant{ParticipantID: id} }

// observerDouble is the slot owner's observations. A call is logged with a
// trailing "*" while the connector admission is held.
type observerDouble struct {
	calls     *calls
	admission *fake.Admission

	health, stopped *client.ConnectorHealth
	polling         *client.ConnectorPolling
	healthErr       error
	stoppedErr      error
	pollingErr      error
	onStopped       func()
	onPolling       func()

	healthQuery     client.ConnectorHealthQuery
	stoppedInstance string
	pollingQuery    client.ConnectorPollingQuery
}

func (o *observerDouble) step(format string, args ...any) {
	if enters, leaves := o.admission.Counts(); enters > leaves {
		format += "*"
	}
	o.calls.add(format, args...)
}

func millis(v uint64) *uint64 { return &v }

func (o *observerDouble) ObserveHealth(_ context.Context, a parts, q client.ConnectorHealthQuery) (*client.ConnectorHealth, error) {
	o.step("observe health %s", a.name)
	o.healthQuery = q
	if o.healthErr != nil {
		return nil, o.healthErr
	}
	if o.health != nil {
		return o.health, nil
	}
	return &client.ConnectorHealth{State: "recent_transport", Reason: "recent_poll_success", LocalReady: true, ObservedAtMillis: millis(10), ValidUntilMillis: millis(20),
		LastPollSuccessMillis: millis(30), LastResponseAcceptedMillis: millis(40), NextRetryMillis: millis(50)}, nil
}
func (o *observerDouble) ObserveOwnerStoppedHealth(_ context.Context, a parts, expected string) (*client.ConnectorHealth, error) {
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
	return &client.ConnectorHealth{State: "stopped", Reason: "owner_stopped", ObservedAtMillis: millis(10), ValidUntilMillis: millis(20)}, nil
}
func (o *observerDouble) ObservePolling(_ context.Context, a parts, q client.ConnectorPollingQuery) (*client.ConnectorPolling, error) {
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
	return &client.ConnectorPolling{State: "recent", ObservedAtMillis: 7, Cycles: millis(1), Errors: millis(2), AgeSeconds: millis(3)}, nil
}

func (h *harness) requireAdmissionFree() {
	h.t.Helper()
	if enters, leaves := h.admission.Counts(); enters != leaves {
		h.t.Fatal("the admission was kept", enters, leaves)
	}
}

// observeState is everything an observation could touch.
type observedState struct {
	current                         *Slot[parts]
	closing, uncertain              bool
	closed                          Closed[parts]
	hasClosed, hasRetained          bool
	opens                           int
	digest, closedParent, operation string
}

func (h *harness) state() observedState {
	state := observedState{current: h.service.current, opens: len(h.service.recentOpens), digest: h.service.closedDigest, closedParent: h.service.closedParentID,
		operation: h.service.closedOperationID, hasRetained: h.service.retained != nil}
	if slot := state.current; slot != nil {
		state.closing, state.uncertain = slot.Closing(), slot.startupUncertain
	}
	if closed := h.service.closed; closed != nil {
		state.closed, state.hasClosed = *closed, true
	}
	return state
}

// recoveryOrigin is a closed slot whose recovery the harness's consent and
// ledger allow.
func (h *harness) recoveryOrigin() client.ConnectorRecoveryOrigin {
	h.t.Helper()
	h.closeForRecovery()
	return h.service.closed.Recovery()
}

// A recovery's steps read the consent under its hold and only then ask the
// ledger. None of them takes the publication gate.
func TestRecoveryStepsReadConsentBeforeTheLedger(t *testing.T) {
	h := newHarness(t)
	origin := h.recoveryOrigin()
	if err := h.service.reserveRecovery(context.Background(), origin); err != nil {
		t.Fatal(err)
	}
	if err := h.service.recheckRecovery(context.Background(), origin); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "approval 1", "reserve runtime", "approval 1", "check 1 runtime")
	if got := h.service.recoveryDisposition(context.Background(), origin, false); got != "unavailable" {
		t.Fatal("an unreserved view of a reserved ledger", got)
	}
	h.ports.ledger.ReleaseRecovery()
	if got := h.service.recoveryDisposition(context.Background(), origin, false); got != "settled" {
		t.Fatal(got)
	}
	h.clock.now = h.ports.approval.ExpiresAt
	if err := h.service.recheckRecovery(context.Background(), origin); !errors.Is(err, errUnavailable) {
		t.Fatal("the constructor's clock was not read", err)
	}
}

// Consent is judged before the ledger: the backend lifetime, the exact
// identity of the closed slot and, under its hold, a current approval of the
// publication's generation that has not expired. Anything else classifies the
// recovery as unknown authority, reserves nothing and never asks the ledger.
func TestRecoveryNeedsCurrentAuthorityBeforeTheLedger(t *testing.T) {
	for name, arrange := range map[string]func(*harness, *client.ConnectorRecoveryOrigin){
		"ended lifetime": func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.service.cancel() },
		"origin owner":   func(_ *harness, o *client.ConnectorRecoveryOrigin) { o.OwnerID = "other" },
		"origin computer": func(_ *harness, o *client.ConnectorRecoveryOrigin) {
			o.ComputerID = "other"
		},
		"profile":            func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.ports.identity.ProfileID = "other" },
		"backend":            func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.ports.identity.BackendGeneration = "other" },
		"build":              func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.ports.identity.BuildID = "other" },
		"not current":        func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.ports.approvalErr = errors.New("withdrawn") },
		"approval withdrawn": func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.ports.withdrawn = true },
		"generation":         func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.ports.approval.Generation++ },
		"expired":            func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.clock.now = h.ports.approval.ExpiresAt },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			origin := h.recoveryOrigin()
			arrange(h, &origin)
			if got := h.service.recoveryDisposition(context.Background(), origin, false); got != "authority_unknown" {
				t.Fatal(got)
			}
			if err := h.service.reserveRecovery(context.Background(), origin); !errors.Is(err, errUnavailable) {
				t.Fatal(err)
			}
			if err := h.service.recheckRecovery(context.Background(), origin); !errors.Is(err, errUnavailable) {
				t.Fatal(err)
			}
			for _, entry := range h.calls.take() {
				if entry != "approval 1" {
					t.Fatal("the ledger was asked without authority", entry)
				}
			}
		})
	}
	h := newHarness(t)
	origin := h.recoveryOrigin()
	h.clock.now = h.ports.approval.ExpiresAt.Add(-time.Millisecond)
	if err := h.service.reserveRecovery(context.Background(), origin); err != nil {
		t.Fatal("consent refused before its expiry", err)
	}
	requireCalls(t, h.calls.take(), "approval 1", "reserve runtime")
}

// Only the very ledger the Close named is asked: a replacement, another one at
// the Close or none leaves the recovery unavailable.
func TestRecoveryAsksOnlyTheOriginalLedger(t *testing.T) {
	for name, arrange := range map[string]func(*harness, *client.ConnectorRecoveryOrigin){
		"replaced":       func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.ports.ledger = &ledgerDouble{p: h.ports} },
		"none now":       func(h *harness, _ *client.ConnectorRecoveryOrigin) { h.ports.ledger = nil },
		"none at Close":  func(_ *harness, o *client.ConnectorRecoveryOrigin) { o.Ledger = nil },
		"none both ways": func(h *harness, o *client.ConnectorRecoveryOrigin) { h.ports.ledger, o.Ledger = nil, nil },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			origin := h.recoveryOrigin()
			arrange(h, &origin)
			if got := h.service.recoveryDisposition(context.Background(), origin, false); got != string(ledger.Unavailable) {
				t.Fatal(got)
			}
			if err := h.service.reserveRecovery(context.Background(), origin); !errors.Is(err, errUnavailable) {
				t.Fatal(err)
			}
			requireCalls(t, h.calls.take(), "approval 1", "approval 1")
		})
	}
}

// The ledger's answer is passed on; its failure is unavailable. A reservation
// needs a positive answer and a recheck a settled ledger, asked as the holder
// of the reservation.
func TestRecoveryLedgerAnswers(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	origin := h.recoveryOrigin()
	h.ports.ledger.disposition = ledger.PendingOperation
	if got := h.service.recoveryDisposition(ctx, origin, false); got != string(ledger.PendingOperation) {
		t.Fatal(got)
	}
	h.ports.ledger.err = errors.New("ledger")
	if got := h.service.recoveryDisposition(ctx, origin, false); got != string(ledger.Unavailable) {
		t.Fatal(got)
	}
	if err := h.service.recheckRecovery(ctx, origin); !errors.Is(err, errUnavailable) {
		t.Fatal("a failed recheck passed", err)
	}
	h.ports.ledger.err = nil
	h.ports.unreserved = true
	if err := h.service.reserveRecovery(ctx, origin); !errors.Is(err, errUnavailable) {
		t.Fatal("an unreserved ledger was taken", err)
	}
	h.ports.unreserved, h.ports.reserveErr = false, errors.New("ledger")
	if err := h.service.reserveRecovery(ctx, origin); !errors.Is(err, errUnavailable) {
		t.Fatal("a failed reservation was taken", err)
	}
	h.ports.reserveErr = nil
	if err := h.service.recheckRecovery(ctx, origin); !errors.Is(err, errUnavailable) {
		t.Fatal("a recheck passed without the reservation", err)
	}
	if err := h.service.reserveRecovery(ctx, origin); err != nil {
		t.Fatal(err)
	}
	h.calls.take()
	if err := h.service.recheckRecovery(ctx, origin); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "approval 1", "check 3 runtime")
	if err := h.service.checkRecovery(ctx, &Closed[parts]{Binding: wire.Binding{}, Publication: origin.Publication}); !errors.Is(err, errUnavailable) {
		t.Fatal("another origin passed the recheck", err)
	}
	if err := h.service.checkRecovery(ctx, nil); err != nil {
		t.Fatal("an ordinary Open has nothing to recheck", err)
	}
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

func TestIdentityOfReadsTheBuildAndTheRootWhenCalled(t *testing.T) {
	build, owner := "early", "early"
	identity := IdentityOf(func() string { return build }, func() authority.PublicationIdentity {
		return authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: owner, ComputerID: "computer"}
	})
	build, owner = "build", "owner"
	want := client.ConnectorIdentity{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	if got := identity(); got != want {
		t.Fatal(got)
	}
}
