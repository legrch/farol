package publication

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// renewalStore reaches a refresh's currentness check and records its bound.
type renewalStore struct {
	repo.PublicationStore
	bound time.Duration
}

func (s *renewalStore) WithOwnerApproval(ctx context.Context, inspect func(repo.ApprovalStatus, *authority.Approval) error) error {
	s.bound = 0
	if until, ok := ctx.Deadline(); ok {
		s.bound = time.Until(until)
	}
	return inspect(repo.ApprovalStatus{}, nil)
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

type renewalCodec struct{ client.PublicationCodec }

type renewalClock struct{}

func (renewalClock) Now() time.Time { return time.Now() }

func renewalRoot(t *testing.T, store repo.PublicationStore) (*Capability, *sync.Mutex) {
	t.Helper()
	effects := &sync.Mutex{}
	s, err := New(Dependencies{Effects: effects, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Claims: func(Gate, func() bool) (func(string) error, error) {
			return func(string) error { return nil }, nil
		},
		Store: store, Codec: renewalCodec{}, Identity: func() authority.PublicationIdentity { return authority.PublicationIdentity{} },
		Clock: func() port.Clock { return renewalClock{} }, Timers: systemclock.System{}, NewID: func() (string, error) { return "id", nil },
		Unavailable: func() error { return errors.New("unavailable") }, PublicationUnknown: func() error { return errors.New("unknown") },
		Native: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	return s, effects
}

// slotParts is an attachment that holds the scopes of its slot.
type slotParts struct{ Renewals }

func slotSession(root *Capability) Session[*slotParts] {
	return Session[*slotParts]{Publications: root, Slot: func(p *slotParts) *Renewals { return &p.Renewals },
		Authority: func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error) {
			return nil, errors.New("foreign publication")
		}}
}

func TestAPublicationWithoutAuthorityIsRefused(t *testing.T) {
	s := slotSession(nil)
	if s.SettingsCurrent(context.Background(), wire.Publication{}) == nil || s.WithApproval(context.Background(), wire.Publication{}, nil) == nil {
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

// The owner refresh follows the attached scope; a slot's poll names the slot's
// own, and only the poll is bounded to five seconds.
func TestRefreshesNameTheirScopeAndBound(t *testing.T) {
	store := &renewalStore{}
	root, _ := renewalRoot(t, store)
	c := slotSession(root)
	var seen []string
	attached := &Renewal{Owner: renewalOwner{"attached", &seen}}
	parts := &slotParts{Renewals{Renewal: &Renewal{Owner: renewalOwner{"slot", &seen}}}}
	c.AttachRenewal(&slotParts{Renewals{Built: attached}})
	ctx := context.Background()
	for name, call := range map[string]struct {
		refresh func() error
		scope   string
		bounded bool
	}{
		"owner": {func() error { return c.RefreshApproval(ctx) }, "attached", false},
		"poll":  {func() error { return c.Renew(ctx, parts) }, "slot", true},
	} {
		seen = nil
		if err := call.refresh(); err == nil || len(seen) != 1 || seen[0] != call.scope {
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
	older, newer := &slotParts{Renewals{Built: &Renewal{}}}, &slotParts{Renewals{Built: &Renewal{}}}
	attached := func() *Renewal { return root.renewal }
	c.AttachRenewal(older)
	c.AttachRenewal(newer)
	c.DetachRenewal(older)
	c.DetachRenewal(nil)
	if older.Renewal != older.Built || attached() != newer.Built {
		t.Fatal("a stale or nil slot detached the current scope")
	}
	c.DetachRenewal(newer)
	if attached() != nil {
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
