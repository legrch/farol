package publication

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// renewalStore reaches a refresh's currentness check and records its bound.
type renewalStore struct {
	repoport.Publications
	bound time.Duration
}

func (s *renewalStore) WithOwnerApproval(ctx context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	s.bound = 0
	if until, ok := ctx.Deadline(); ok {
		s.bound = time.Until(until)
	}
	return inspect(repoport.ApprovalStatus{}, nil)
}

// renewalOwner records that a refresh chose its scope.
type renewalOwner struct {
	name string
	seen *[]string
}

func (o renewalOwner) WithCurrent(context.Context, func(*authority.Binding) error) error {
	*o.seen = append(*o.seen, o.name)
	return errors.New("refused by " + o.name)
}

type renewalCodec struct {
	clientport.PublicationCodec
}

type renewalClock struct{}

func (renewalClock) Now() time.Time { return time.Now() }

func renewalRoot(t *testing.T, store repoport.Publications) (*Capability, *sync.Mutex) {
	t.Helper()
	effects := &sync.Mutex{}
	s, err := New(Deps{
		Effects:    effects,
		Projection: &sync.RWMutex{},
		Fence:      &sync.Mutex{},
		State:      &sync.Mutex{},
		Claims: func(Gate, func() bool) (func(string) error, error) {
			return func(string) error { return nil }, nil
		},
		Store:              store,
		Codec:              renewalCodec{},
		Identity:           func() authority.PublicationIdentity { return authority.PublicationIdentity{} },
		Clock:              func() clock.Clock { return renewalClock{} },
		Timers:             systemclock.System{},
		NewID:              func() (string, error) { return "id", nil },
		Unavailable:        func() error { return errors.New("unavailable") },
		PublicationUnknown: func() error { return errors.New("unknown") },
		Native:             func() bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, effects
}

// slotParts is an attachment that holds the scopes of its slot.
type slotParts struct {
	Renewals
}

func slotSession(root *Capability) Session[*slotParts] {
	return Session[*slotParts]{
		Publications: root,
		Slot:         func(p *slotParts) *Renewals { return &p.Renewals },
		Authority: func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
			return nil, errors.New("foreign publication")
		},
	}
}

func TestAPublicationWithoutAuthorityIsRefused(t *testing.T) {
	s := slotSession(nil)
	if s.SettingsCurrent(context.Background(), identity.Publication{}) == nil || s.WithApproval(context.Background(), capabilityport.WithApprovalParams{
		Publication: identity.Publication{},
		Inspect:     nil,
	}) == nil {
		t.Fatal("a publication without authority was accepted")
	}
}

func TestGateHoldsTheEffectsGate(t *testing.T) {
	root, effects := renewalRoot(t, &renewalStore{})
	cause := errors.New("cause")
	err := (Session[*slotParts]{Publications: root}).HoldPublication(func() error {
		if effects.TryLock() {
			effects.Unlock()
			t.Fatal("publication IO outside the effects gate")
		}
		return cause
	})
	if err != cause || !effects.TryLock() {
		t.Fatal("gate kept or cause lost", err)
	}
}

// Only the slot poll consults the bound admission and uses a five-second bound.
func TestRefreshesNameTheirScopeAndBound(t *testing.T) {
	store := &renewalStore{}
	root, _ := renewalRoot(t, store)
	c := slotSession(root)
	var seen []string
	attached := builtSlot(identity.ChatGPT)
	attached.Built.Owner = renewalOwner{"attached", &seen}
	parts := &slotParts{Renewals{Renewal: &Renewal{Owner: renewalOwner{"slot", &seen}}}}
	c.AttachRenewal(&slotParts{*attached})
	ctx := context.Background()
	for name, call := range map[string]struct {
		refresh func() error
		scope   []string
		bounded bool
	}{
		"owner": {func() error { return c.RefreshApproval(ctx) }, nil, false},
		"poll":  {func() error { return c.Renew(ctx, parts) }, []string{"slot"}, true},
	} {
		seen = nil
		if err := call.refresh(); err == nil || !slices.Equal(seen, call.scope) {
			t.Fatal(name, "refreshed another scope", seen, err)
		}
		if bounded := store.bound > 4*time.Second && store.bound <= 5*time.Second; bounded != call.bounded || !call.bounded && store.bound != 0 {
			t.Fatal(name, "bound", store.bound)
		}
	}
}

// A poll that ends behind a held gate is no error, so the slot's renewal goes
// on with its next tick.
func TestRenewEndingBehindAHeldGateIsNoError(t *testing.T) {
	root, effects := renewalRoot(t, &renewalStore{})
	c := slotSession(root)
	effects.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Renew(ctx, &slotParts{}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Error("the poll outlived its context behind a held gate")
	}
	effects.Unlock()
}

// A stale or missing slot never detaches the scope a newer slot attached.
func TestRenewalDetachesOnlyItsOwnScope(t *testing.T) {
	root, _ := renewalRoot(t, &renewalStore{})
	c := slotSession(root)
	older, newer := &slotParts{*builtSlot(identity.ChatGPT)}, &slotParts{*builtSlot(identity.ChatGPT)}
	current := func() *Renewal { return root.renewals.get(identity.ChatGPT) }
	c.AttachRenewal(older)
	c.AttachRenewal(newer)
	c.DetachRenewal(older)
	c.DetachRenewal(nil)
	if older.Renewal != older.Built || current() != newer.Built {
		t.Fatal("a stale or nil slot detached the current scope")
	}
	c.DetachRenewal(newer)
	if current() != nil {
		t.Fatal("the current slot did not detach its scope")
	}
}

func TestHoldPublicationRunsUnderTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	session := Session[int]{Publications: h.svc}
	held := false
	if err := session.HoldPublication(func() error { held = mutexHeld(&h.effects); return nil }); err != nil || !held {
		t.Fatal(err, held)
	}
	refused := errors.New("refused")
	if err := session.HoldPublication(func() error { return refused }); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if err := session.HoldPublication(nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if mutexHeld(&h.effects) {
		t.Fatal("effects left held")
	}
}

// A withdrawal waits for an admission under way, its caller's end included.
func TestHoldWithdrawalWaitsForTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	h.timers.armed = make(chan time.Duration, 8)
	h.effects.Lock()
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	held, done := false, make(chan error, 1)
	go func() {
		done <- Session[int]{Publications: h.svc}.HoldWithdrawal(ended, func(ctx context.Context) error {
			held = mutexHeld(&h.effects)
			return ctx.Err()
		})
	}()
	if bound, retry := <-h.timers.armed, <-h.timers.armed; bound != admissionLimit || retry != gateRetry {
		t.Fatal(bound, retry)
	}
	h.effects.Unlock()
	h.timers.expire()
	if err := <-done; err != nil || !held || mutexHeld(&h.effects) {
		t.Fatal(err, held)
	}
}

// A holder that hangs keeps no right alive: past the bound the withdrawal runs
// without the gate and leaves the gate to its holder.
func TestHoldWithdrawalRunsAfterTheBound(t *testing.T) {
	h := newHarness(t)
	h.timers.armed = make(chan time.Duration, 8)
	h.effects.Lock()
	refused, done := errors.New("refused"), make(chan error, 1)
	go func() {
		done <- Session[int]{Publications: h.svc}.HoldWithdrawal(context.Background(), func(ctx context.Context) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return refused
		})
	}()
	<-h.timers.armed
	<-h.timers.armed
	h.timers.expireFirst()
	if bound := <-h.timers.armed; bound != readbackBound {
		t.Fatal("withdrawal bound", bound)
	}
	if err := <-done; !errors.Is(err, refused) || !mutexHeld(&h.effects) {
		t.Fatal(err)
	}
	h.effects.Unlock()
	if err := (Session[int]{Publications: h.svc}).HoldWithdrawal(context.Background(), nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
}

// Channel waits let the test clock advance while a slot queues for the gate.
type queuedEffects chan struct{}

func (q queuedEffects) Lock() {
	q <- struct{}{}
}

func (q queuedEffects) Unlock() {
	<-q
}

func (q queuedEffects) TryLock() bool {
	select {
	case q <- struct{}{}:
		return true
	default:
		return false
	}
}

type waitingWrite struct {
	*harness
	release chan struct{}
}

func (w waitingWrite) UpdateApproval(ctx context.Context, params repoport.ApprovalParams) error {
	<-w.release
	return w.harness.UpdateApproval(ctx, params)
}

func TestLocalWithdrawalWaitsForPublicationWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, prepare := publishable(t)
		h.svc.timers = systemclock.System{}
		h.svc.effects = make(queuedEffects, 1)
		store := waitingWrite{
			harness: h,
			release: make(chan struct{}),
		}
		h.svc.store = store
		session := Session[int]{
			Publications: h.svc,
			Waits:        true,
		}
		published := make(chan error, 1)
		go func() {
			_, err := h.svc.Publish(t.Context(), capabilityport.DocumentPublishParams{
				Operation: "publish",
				Prepare:   prepare,
			})
			published <- err
		}()
		synctest.Wait()
		withdrawn := make(chan error, 1)
		go func() {
			withdrawn <- session.HoldWithdrawal(t.Context(), func(ctx context.Context) error {
				if len(h.updates) != 1 {
					return errors.New("withdrawal crossed the Store write")
				}
				return ctx.Err()
			})
		}()
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if len(withdrawn) != 0 {
			t.Error("early withdrawal")
		}
		close(store.release)
		if err := <-published; err != nil {
			t.Error(err)
		}
		if err := <-withdrawn; err != nil {
			t.Error(err)
		}
	})
}
