package publication_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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

func (o renewalOwner) WithCurrent(context.Context, func(*peer.TaskBinding) error) error {
	*o.seen = append(*o.seen, o.name)
	return errors.New("refused by " + o.name)
}

type renewalCodec struct{ client.PublicationCodec }

type renewalClock struct{}

func (renewalClock) Now() time.Time { return time.Now() }

func renewalRoot(t *testing.T, store repo.PublicationStore) (*publication.Service, *sync.Mutex) {
	t.Helper()
	effects := &sync.Mutex{}
	s, err := publication.New(publication.Dependencies{Effects: effects, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Claims: func(publication.Gate, func() bool) (publication.Claims, error) {
			return publication.ClaimFunc(func(string) error { return nil }), nil
		},
		Store: store, Codec: renewalCodec{}, Identity: func() authority.PublicationIdentity { return authority.PublicationIdentity{} },
		Clock: func() port.Clock { return renewalClock{} }, Timers: systemclock.System{}, NewID: func() (string, error) { return "id", nil },
		Unavailable: func() error { return errors.New("unavailable") }, PublicationUnknown: func() error { return errors.New("unknown") }})
	if err != nil {
		t.Fatal(err)
	}
	return s, effects
}

// slotParts is an attachment that holds the scopes of its slot.
type slotParts struct{ publication.Renewals }

func slotSession(root *publication.Service) publication.Session[*slotParts] {
	return publication.Session[*slotParts]{Publications: root, Slot: func(p *slotParts) *publication.Renewals { return &p.Renewals },
		Authority: func(context.Context, domain.Publication) (capability.CurrentOwnerApproval, error) {
			return nil, errors.New("foreign publication")
		}}
}

func TestAPublicationWithoutAuthorityIsRefused(t *testing.T) {
	s := slotSession(nil)
	if s.SettingsCurrent(context.Background(), domain.Publication{}) == nil || s.WithApproval(context.Background(), domain.Publication{}, nil) == nil {
		t.Fatal("a publication without authority was accepted")
	}
}

func TestGateHoldsTheEffectsGate(t *testing.T) {
	root, effects := renewalRoot(t, &renewalStore{})
	cause := errors.New("cause")
	err := (publication.Session[*slotParts]{Publications: root}).HoldPublication(func() error {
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

// The owner refresh follows the attached scope; a slot refresh and its poll
// name the slot's own, and only the poll is bounded to five seconds.
func TestRefreshesNameTheirScopeAndBound(t *testing.T) {
	store := &renewalStore{}
	root, _ := renewalRoot(t, store)
	c := slotSession(root)
	var seen []string
	attached := &publication.Renewal{Owner: renewalOwner{"attached", &seen}}
	parts := &slotParts{publication.Renewals{Renewal: &publication.Renewal{Owner: renewalOwner{"slot", &seen}}}}
	c.AttachRenewal(&slotParts{publication.Renewals{Built: attached}})
	ctx := context.Background()
	for name, call := range map[string]struct {
		refresh func() error
		scope   string
		bounded bool
	}{
		"owner": {func() error { return c.RefreshApproval(ctx) }, "attached", false},
		"slot":  {func() error { return c.RefreshSlotApproval(ctx, parts) }, "slot", false},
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
	older, newer := &slotParts{publication.Renewals{Built: &publication.Renewal{}}}, &slotParts{publication.Renewals{Built: &publication.Renewal{}}}
	attached := func() *publication.Renewal { return publication.FixtureOf(root).Renewal() }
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
