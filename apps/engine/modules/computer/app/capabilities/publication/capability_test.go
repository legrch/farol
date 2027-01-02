package publication

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

var (
	errStatus    = errors.New("status")
	errUnknownIO = errors.New("unknown io")
)

// harness is one Capability over real locks, a claim set that reads the
// revocation with the State gate held, and a scripted Store, codec, clock
// and timers. The harness is the Capability's Store and codec.
type harness struct {
	ownerErr   func(read int) error // fails one owner read before it inspects
	effects    sync.Mutex
	projection sync.RWMutex
	fence      sync.Mutex
	state      sync.Mutex

	svc     *Capability
	claimed []string
	refuse  error // the next claim refusal
	// stateHeld records whether each claim saw the State gate held.
	stateHeld []bool

	beforeWrite *repoport.ApprovalStatus
	status      repoport.ApprovalStatus
	statusErr   error
	statuses    int
	afterClaim  func()

	// Publish.
	updates   []authority.Approval
	updateErr error
	digested  []authority.Approval
	digestErr error

	// Refresh.
	identity     authority.PublicationIdentity
	now          time.Time
	ids          int
	access       authority.Snapshot
	participants []string
	owner        func(read int) (repoport.ApprovalStatus, *authority.Approval)
	ownerReads   int
	ownerCtx     context.Context
	// ownerHeld records whether each owner read saw the projection held for
	// writing: a held reader lock would still admit another reader.
	ownerHeld  []bool
	renewed    []authority.Approval
	published  int
	renewErr   error
	afterRenew func()
	// preRefusal is the Store's classified refusal of a publication its own
	// callback declined.
	preRefusal error
	onSnapshot func()
	onOwner    func(context.Context)
	timers     fakeTimers
	// unmounted is a root without a native workspace.
	unmounted bool
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{status: repoport.ApprovalStatus{Revision: 7}}
	svc, err := New(h.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	return h
}

func (h *harness) dependencies() Deps {
	return Deps{
		Effects:    &h.effects,
		Projection: &h.projection,
		Fence:      &h.fence,
		State:      &h.state,
		Claims: claimsStub(func(state Gate, revoked func() bool) (func(string) error, error) {
			return func(operation string) error {
				state.Lock()
				defer state.Unlock()
				h.stateHeld = append(h.stateHeld, !h.state.TryLock())
				if h.afterClaim != nil {
					defer h.afterClaim()
				}
				if revoked() || operation == "" {
					return workspace.Unavailable()
				}
				if h.refuse != nil {
					err := h.refuse
					h.refuse = nil
					return err
				}
				h.claimed = append(h.claimed, operation)
				return nil
			}, nil
		}),
		Store:    h,
		Codec:    h,
		Identity: publicationIdentityStub(func() authority.PublicationIdentity { return h.identity }),
		Clock:    currentClockStub(func() clock.Clock { return h }),
		Timers:   &h.timers,
		IDs: mintStub(func() (string, error) {
			h.ids++
			return "refresh-" + strconv.Itoa(h.ids), nil
		}),

		Native: hasNativeStub(func() bool { return !h.unmounted }),
	}
}

func (h *harness) Now() time.Time {
	return h.now
}

func (h *harness) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	participant := params.ParticipantID
	inspect := params.Inspect

	h.participants = append(h.participants, participant)
	if h.onSnapshot != nil {
		h.onSnapshot()
	}
	return inspect(h.access)
}

func (h *harness) Status(context.Context) (repoport.ApprovalStatus, error) {
	h.statuses++
	if h.beforeWrite != nil && len(h.updates) == 0 {
		return *h.beforeWrite, nil
	}
	return h.status, h.statusErr
}

func (h *harness) UpdateApproval(_ context.Context, p repoport.ApprovalParams) error {
	h.updates = append(h.updates, p.Approval)
	return h.updateErr
}

func (h *harness) WithOwnerApproval(ctx context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	h.ownerReads++
	h.ownerCtx = ctx
	held := !h.projection.TryRLock()
	if !held {
		h.projection.RUnlock()
	}
	h.ownerHeld = append(h.ownerHeld, held)
	if h.owner == nil {
		return workspace.Unavailable()
	}
	if h.ownerErr != nil {
		if err := h.ownerErr(h.ownerReads); err != nil {
			return err
		}
	}
	status, approval := h.owner(h.ownerReads)
	if h.onOwner != nil {
		h.onOwner(ctx)
	}
	return inspect(status, approval)
}

func (h *harness) UpdateApprovalWithPublication(_ context.Context, params repoport.UpdateApprovalWithPublicationParams) error {
	p := params.Approval
	publish := params.Publish

	h.renewed = append(h.renewed, p.Approval)
	if err := publish(func() error { h.published++; return nil }); err != nil {
		if h.preRefusal != nil {
			return h.preRefusal
		}
		return err
	}
	if h.afterRenew != nil {
		h.afterRenew()
	}
	return h.renewErr
}

func (h *harness) OutcomeUnknown(err error) bool {
	return errors.Is(err, errUnknownIO)
}

func (h *harness) ApprovalDigest(a authority.Approval) (string, error) {
	h.digested = append(h.digested, a)
	return "digest-" + strconv.FormatUint(a.Generation, 10), h.digestErr
}

// fakeTimers records each bound; a test expires the latest timer by hand.
type fakeTimers struct {
	mu      sync.Mutex
	bounds  []time.Duration
	fires   []chan time.Time
	stopped int
	// armed, when set, receives each new timer's bound.
	armed chan time.Duration
}

func (f *fakeTimers) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := make(chan time.Time, 1)
	f.bounds, f.fires = append(f.bounds, d), append(f.fires, c)
	if f.armed != nil {
		select {
		case f.armed <- d:
		default:
		}
	}
	return c, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.stopped++
		return true
	}
}

func (f *fakeTimers) Ticker(time.Duration) (<-chan time.Time, func()) {
	panic("no ticker")
}

// expire fires the latest timer.
func (f *fakeTimers) expire() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fires[len(f.fires)-1] <- time.Time{}
}

// expireFirst fires the first timer: a bounded refresh's own bound.
func (f *fakeTimers) expireFirst() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fires[0] <- time.Time{}
}

// counts reports how many timers were made and stopped.
func (f *fakeTimers) counts() (made, stopped int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bounds), f.stopped
}

// mutexHeld reports whether m is held, releasing it at once when free.
func mutexHeld(m *sync.Mutex) bool {
	if m.TryLock() {
		m.Unlock()
		return false
	}
	return true
}

func TestNewRequiresEveryPort(t *testing.T) {
	h := &harness{}
	full := h.dependencies()
	for name, edit := range map[string]func(*Deps){
		"effects":    func(d *Deps) { d.Effects = nil },
		"projection": func(d *Deps) { d.Projection = nil },
		"fence":      func(d *Deps) { d.Fence = nil },
		"state":      func(d *Deps) { d.State = nil },
		"claims":     func(d *Deps) { d.Claims = nil },
		"store":      func(d *Deps) { d.Store = nil },
		"codec":      func(d *Deps) { d.Codec = nil },
		"identity":   func(d *Deps) { d.Identity = nil },
		"clock":      func(d *Deps) { d.Clock = nil },
		"timers":     func(d *Deps) { d.Timers = nil },
		"ids":        func(d *Deps) { d.IDs = nil },

		"native": func(d *Deps) { d.Native = nil },
	} {
		d := full
		edit(&d)
		if s, err := New(d); !errors.Is(err, errDependencies) || s != nil {
			t.Fatal(name, err)
		}
	}
	d := full
	d.Claims = claimsStub(func(Gate, func() bool) (func(string) error, error) { return nil, nil })
	if s, err := New(d); !errors.Is(err, errDependencies) || s != nil {
		t.Fatal("nil claim set", err)
	}
	failed := errors.New("claims")
	d.Claims = claimsStub(func(Gate, func() bool) (func(string) error, error) { return nil, failed })
	if s, err := New(d); !errors.Is(err, failed) || s != nil {
		t.Fatal("claim set failure", err)
	}
}

// announcedGate announces the first Lock before it blocks.
type announcedGate struct {
	*sync.Mutex
	entering chan struct{}
	once     sync.Once
}

func (g *announcedGate) Lock() {
	g.once.Do(func() { close(g.entering) })
	g.Mutex.Lock()
}

// Snapshot copies the record and the uncertainty under R; a reader never holds the live record.
func TestSnapshotCopiesUnderTheStateGate(t *testing.T) {
	h := newHarness(t)
	h.svc.known, h.svc.unknown = &publication.Known{Publication: identity.Publication{Fence: "1"}}, true
	gate := &announcedGate{
		Mutex:    &h.state,
		entering: make(chan struct{}),
	}
	h.svc.state = gate
	h.state.Lock()
	type read struct {
		known   *publication.Known
		unknown bool
	}
	done := make(chan read, 1)
	go func() {
		known, unknown := h.svc.snapshot()
		done <- read{known, unknown}
	}()
	select {
	case <-gate.entering:
	case <-done:
		t.Fatal("Snapshot did not take R")
	}
	if len(done) != 0 {
		t.Fatal("Snapshot did not wait for R")
	}
	h.state.Unlock()
	out := <-done
	if out.known == nil || out.known == h.svc.known || out.known.Publication.Fence != "1" || !out.unknown {
		t.Fatal(out)
	}
	h.svc.known = nil
	if known, _ := h.svc.snapshot(); known != nil {
		t.Fatal("absent record copied", known)
	}
}

// The claim set is built over the State gate itself and reads the
// revocation with it held, so a poison and a claim are one decision.
func TestNewBuildsTheClaimSetOverTheStateGate(t *testing.T) {
	h := &harness{}
	var gate Gate
	d := h.dependencies()
	inner := d.Claims.(claimsStub)
	d.Claims = claimsStub(func(state Gate, revoked func() bool) (func(string) error, error) {
		gate = state
		return inner(state, revoked)
	})
	svc, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	if gate != Gate(&h.state) {
		t.Fatal("claim set gate is not the State gate")
	}
	if err := svc.claims.Consume("op"); err != nil || len(h.stateHeld) != 1 || !h.stateHeld[0] {
		t.Fatal("claim", err, h.stateHeld)
	}
	svc.Poison()
	if err := svc.claims.Consume("after"); !errors.As(err, new(*domain.WorkspaceFailure)) || len(h.claimed) != 1 {
		t.Fatal("unknown root claimed", err, h.claimed)
	}
}

// The owner's own currentness holds F, then R, across the inspection.
func TestWithRenewalCurrentHoldsTheRootGatesForTheOwner(t *testing.T) {
	h := renewable(t)
	fence, state := false, false
	if err := h.svc.withRenewalCurrent(context.Background(), nil, func() error {
		fence, state = mutexHeld(&h.fence), mutexHeld(&h.state)
		return nil
	}); err != nil || !fence || !state {
		t.Fatal(err, fence, state)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("gate left held")
	}
}

// A slot renewal is current only while it is the attached renewal of the
// same publication and host identity; the check runs inside the slot
// owner's own currentness and takes no root gate again.
func TestWithRenewalCurrentChecksTheAttachedSlot(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*harness, *Renewal, *slot)
		ok   bool
	}{
		"current":     {ok: true},
		"no binding":  {edit: func(_ *harness, _ *Renewal, s *slot) { s.binding = nil }},
		"unknown":     {edit: func(h *harness, _ *Renewal, _ *slot) { h.svc.unknown = true }},
		"detached":    {edit: func(h *harness, _ *Renewal, _ *slot) { h.svc.renewals.set(identity.ChatGPT, &Renewal{}) }},
		"no record":   {edit: func(h *harness, _ *Renewal, _ *slot) { h.svc.known = nil }},
		"republished": {edit: func(h *harness, _ *Renewal, _ *slot) { h.svc.known.Publication.SettingsRevision = "other" }},
		"profile":     {edit: func(_ *harness, r *Renewal, _ *slot) { r.Host.ProfileID = "other" }},
		"backend":     {edit: func(_ *harness, r *Renewal, _ *slot) { r.Host.BackendGeneration = "other" }},
	} {
		t.Run(name, func(t *testing.T) {
			h := renewable(t)
			owner := &slot{
				binding: &authority.Binding{},
				h:       h,
			}
			renewal := &Renewal{
				Owner:       owner,
				Publication: h.svc.known.Publication,
				Host: connector.Host{
					Client:              identity.ChatGPT,
					ProfileID:           "profile",
					BackendGeneration:   "backend",
					ConnectorGeneration: 2,
				},
			}
			h.svc.renewals.set(renewal.Host.Client, renewal)
			if tc.edit != nil {
				tc.edit(h, renewal, owner)
			}
			called := false
			err := h.svc.withRenewalCurrent(context.Background(), renewal, func() error { called = true; return nil })
			if (err == nil) != tc.ok || called != tc.ok || owner.calls != 1 || (!tc.ok && !errors.As(err, new(*domain.WorkspaceFailure))) {
				t.Fatal(err, called, owner.calls)
			}
		})
	}
}

// The owner's own renewal checks currentness under F, then R, and takes no
// effects gate for it: the post-commit check runs inside the held effects.
func TestRenewalCurrentnessTakesTheFenceBeforeTheRootState(t *testing.T) {
	h := newLeasing(t)
	inspect := func() error { return nil }
	h.effects.Lock()
	defer h.effects.Unlock()
	h.state.Lock()
	done := make(chan error, 1)
	go func() { done <- h.svc.withRenewalCurrent(t.Context(), nil, inspect) }()
	for deadline := time.Now().Add(10 * time.Second); !mutexHeld(&h.fence); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			h.state.Unlock()
			t.Fatal("the fence was not taken before the root state")
		}
	}
	h.state.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// The owner's own renewal is not current beside a withdrawal under way.
func TestRenewalCurrentnessRefusesBesideAWithdrawalUnderWay(t *testing.T) {
	h := newLeasing(t)
	h.svc.bar()
	if err := h.svc.withRenewalCurrent(t.Context(), nil, func() error { t.Fatal("inspected"); return nil }); !errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("current", err)
	}
}

type freshIDs func() (string, error)

func (f freshIDs) NewID() (string, error) {
	return f()
}

type publicationIdentityStub func() authority.PublicationIdentity

func (f publicationIdentityStub) PublicationIdentity() authority.PublicationIdentity {
	return f()
}

type hasNativeStub func() bool

func (f hasNativeStub) HasNative() bool {
	return f()
}

type currentClockStub func() clock.Clock

func (f currentClockStub) CurrentClock() clock.Clock {
	return f()
}

type claimsStub func(Gate, func() bool) (func(string) error, error)

func (f claimsStub) BuildClaims(p capabilityport.ClaimsParams) (capabilityport.Operations, error) {
	claim, err := f(p.State.(Gate), p.Root.Unknown)
	if claim == nil {
		return nil, err
	}
	return publicationClaim(claim), err
}

type publicationClaim func(string) error

func (f publicationClaim) Consume(op string) error {
	return f(op)
}

type mintStub func() (string, error)

func (f mintStub) NewID() (string, error) {
	return f()
}

func matchesRefusal(err, want error) bool {
	if errors.Is(err, want) {
		return true
	}
	var got *domain.WorkspaceFailure
	return errors.As(err, &got) && reflect.DeepEqual(got, want)
}
