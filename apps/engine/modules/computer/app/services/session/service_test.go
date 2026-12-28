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

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
	resumable   bool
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
func (r *rootDouble) Resumable() bool       { return r.resumable }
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

type guardDouble struct{ calls *calls }

func (g guardDouble) Close() { g.calls.add("guard close") }

type transportDouble struct {
	calls    *calls
	endpoint connector.Endpoint
	closeErr error
	// onClose is what happens while a Close is awaited.
	onClose func()
}

func (t *transportDouble) Endpoint() connector.Endpoint { return t.endpoint }
func (t *transportDouble) Close(context.Context) error {
	t.calls.add("transport close")
	if t.onClose != nil {
		t.onClose()
	}
	return t.closeErr
}
func (t *transportDouble) Retire() { t.calls.add("transport retire") }
func (t *transportDouble) PublishLaunch(context.Context, []byte) (string, string, error) {
	return "", "", errUnavailable
}

type ownerDouble struct {
	calls      *calls
	releaseErr error
	confirmErr error
}

func (o *ownerDouble) Withdraw(context.Context) error { o.calls.add("owner withdraw"); return nil }
func (o *ownerDouble) WithdrawOriginalStop(_ context.Context, parent string) error {
	o.calls.add("owner withdraw stop %s", parent)
	return nil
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
	binding   connector.Binding
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	c := &calls{}
	h := &harness{t: t, calls: c, admission: fake.NewAdmission(), clock: &clockDouble{now: time.UnixMilli(1900000000000)},
		root: &rootDouble{calls: c, resumable: true}, stop: &stopDouble{calls: c},
		owner:   &ownerDouble{calls: c},
		binding: connector.Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "7"}}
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
	slot := h.service.install(SlotSpec[parts]{Guard: guardDouble{h.calls}, Host: repo.ConnectorHost{RuntimeID: h.binding.RuntimeID},
		Publication: connector.Publication{Fence: "1", Generation: "3"}, Owner: h.owner, ChallengeDigest: "challenge", Attachment: parts{name}})
	slot.transport = h.transport
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	slot.startupUncertain = false
	slot.participant = &Participant{Generation: h.binding.ConnectorGeneration, Seal: sealOf("participant-" + name)}
	h.service.runRenewal(slot, renewal)
	return slot
}

func (h *harness) close(operation string, change func(*CloseCommand)) (*CloseResult, error) {
	cmd := CloseCommand{OperationID: operation, Binding: h.binding, Ordinary: true, OwnerID: "owner", ComputerID: "computer",
		Ledger: h.ports.ledger,
		Acknowledge: func(recovery string) (string, error) {
			h.calls.add("acknowledge %s", recovery)
			return "digest-" + operation, nil
		}}
	if change != nil {
		change(&cmd)
	}
	return h.service.Close(context.Background(), cmd)
}

func requireCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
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
		if s, err := New(d); !errors.Is(err, ErrDependencies) || s != nil {
			t.Fatal(name, "accepted", err)
		}
	}
}

// The nil and ended contexts of Enter are pinned through Fixture.Hold.
func TestAnOperationRefusesAWaiterWhoseContextEndsWithTheServiceRefusal(t *testing.T) {
	h := newHarness(t)
	h.admission.Hold()
	waiting, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.service.CurrentStopBinding(waiting, CurrentStopBindingQuery{})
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

// Every entry point waits for the one injected admission and releases it.
func TestEveryOperationWaitsForTheOneAdmission(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.calls.take()
	operations := map[string]func() error{
		"close": func() error { _, err := h.close("close", nil); return err },
		"stop binding": func() error {
			_, err := h.service.CurrentStopBinding(context.Background(), CurrentStopBindingQuery{})
			return err
		},
		"verify close": func() error {
			_, err := h.service.VerifyOriginalClose(context.Background(), VerifyOriginalCloseQuery{})
			return err
		},
		"hold": func() error {
			release, err := FixtureOf(h.service).Hold(context.Background())
			if err == nil {
				release()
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

func TestShutdownCancelsTheLifetimeBeforeWaitingForTheAdmission(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.calls.take()
	h.admission.Hold()
	released := false
	t.Cleanup(func() {
		if !released {
			h.admission.Release()
		}
	})
	done := make(chan error, 1)
	go func() {
		_, err := h.service.Shutdown(context.Background(), ShutdownCommand{})
		done <- err
	}()
	bound, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := h.admission.AwaitWaiting(bound, 1); err != nil {
		t.Fatal("shutdown did not wait for the admission", err)
	}
	if h.lifetime.Err() == nil {
		t.Fatal("shutdown waited before cancelling the lifetime")
	}
	// The cancelled lifetime already ends the renewal; nothing else happens
	// before the admission.
	before := h.calls.take()
	if len(before) > 1 || len(before) == 1 && before[0] != "renewal joined" {
		t.Fatal("shutdown closed the slot without the admission", before)
	}
	h.admission.Release()
	released = true
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	after := slices.DeleteFunc(append(before, h.calls.take()...), func(call string) bool { return call == "renewal joined" })
	requireCalls(t, after, "guard close", "detach first", "transport close", "owner withdraw")
}

func TestShutdownRevokesARetainedParticipantOnceAndNeverRetries(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	if h.service.retained == nil {
		t.Fatal("clean ordinary close did not retain")
	}
	h.calls.take()
	h.root.withdrawErr = errors.New("lost revocation reply")
	if _, err := h.service.Shutdown(context.Background(), ShutdownCommand{}); !errors.Is(err, h.root.withdrawErr) {
		t.Fatal("unacknowledged revocation not reported", err)
	}
	requireCalls(t, h.calls.take(), "withdraw retained participant-first")
	h.root.withdrawErr = nil
	if _, err := h.service.Shutdown(context.Background(), ShutdownCommand{}); err == nil {
		t.Fatal("a later shutdown forgot the unknown revocation")
	}
	requireCalls(t, h.calls.take())
	if h.service.retained == nil {
		t.Fatal("unknown revocation dropped the participant")
	}
}

func TestShutdownRevokesAndForgetsAnAcknowledgedRetainedParticipant(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	h.calls.take()
	if _, err := h.service.Shutdown(context.Background(), ShutdownCommand{}); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "withdraw retained participant-first")
	if h.service.retained != nil {
		t.Fatal("acknowledged revocation kept the participant")
	}
}

func TestCurrentStopBindingRefusesEveryIncompleteSlot(t *testing.T) {
	h := newHarness(t)
	query := func() error {
		_, err := h.service.CurrentStopBinding(context.Background(), CurrentStopBindingQuery{})
		return err
	}
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("no slot", err)
	}
	slot := h.service.install(SlotSpec[parts]{Guard: guardDouble{h.calls}, Owner: h.owner})
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("uncertain startup", err)
	}
	slot.startupUncertain = false
	slot.opened = connector.Opened{}
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("no runtime", err)
	}
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	out, err := h.service.CurrentStopBinding(context.Background(), CurrentStopBindingQuery{})
	if err != nil || out.Binding != h.binding {
		t.Fatal("current binding", out, err)
	}
	h.service.current.closing = true
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("closing", err)
	}
}

func TestVerifyOriginalCloseMatchesOnlyTheExactAcknowledgement(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", func(c *CloseCommand) { c.OriginalStopParent = "parent" }); err != nil {
		t.Fatal(err)
	}
	exact := VerifyOriginalCloseQuery{ParentID: "parent", OperationID: "close", ReceiptDigest: "digest-close", BackendGeneration: "backend", RuntimeID: "runtime"}
	if _, err := h.service.VerifyOriginalClose(context.Background(), exact); err != nil {
		t.Fatal("exact acknowledgement refused", err)
	}
	for name, change := range map[string]func(*VerifyOriginalCloseQuery){
		"parent":         func(q *VerifyOriginalCloseQuery) { q.ParentID = "other" },
		"empty parent":   func(q *VerifyOriginalCloseQuery) { q.ParentID = "" },
		"operation":      func(q *VerifyOriginalCloseQuery) { q.OperationID = "other" },
		"empty op":       func(q *VerifyOriginalCloseQuery) { q.OperationID = "" },
		"digest":         func(q *VerifyOriginalCloseQuery) { q.ReceiptDigest = "digest-other" },
		"empty digest":   func(q *VerifyOriginalCloseQuery) { q.ReceiptDigest = "" },
		"backend":        func(q *VerifyOriginalCloseQuery) { q.BackendGeneration = "other" },
		"runtime":        func(q *VerifyOriginalCloseQuery) { q.RuntimeID = "other" },
		"everything off": func(q *VerifyOriginalCloseQuery) { *q = VerifyOriginalCloseQuery{} },
	} {
		q := exact
		change(&q)
		if _, err := h.service.VerifyOriginalClose(context.Background(), q); !errors.Is(err, errUnavailable) {
			t.Fatal(name, "accepted", err)
		}
	}
	h.open("second")
	if _, err := h.service.VerifyOriginalClose(context.Background(), exact); !errors.Is(err, errUnavailable) {
		t.Fatal("verified while a slot is current", err)
	}
}

func TestVerifyOriginalCloseRefusesWithoutAClose(t *testing.T) {
	h := newHarness(t)
	q := VerifyOriginalCloseQuery{ParentID: "parent", OperationID: "close", ReceiptDigest: "digest-close", BackendGeneration: "backend", RuntimeID: "runtime"}
	if _, err := h.service.VerifyOriginalClose(context.Background(), q); !errors.Is(err, errUnavailable) {
		t.Fatal("verified with no Close", err)
	}
}
