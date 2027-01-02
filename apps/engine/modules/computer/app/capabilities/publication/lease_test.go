package publication

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

var leasePublication = identity.Publication{
	Fence:            "1",
	StoreRevision:    "4",
	SettingsRevision: "8",
	Generation:       "3",
}

// leasing is a harness with one published record at fence 1 and an owner read
// that answers with the status and approval it holds.
type leasing struct {
	*harness
	status   repoport.ApprovalStatus
	approval authority.Approval
}

func newLeasing(t *testing.T) *leasing {
	t.Helper()
	h := &leasing{
		harness: newHarness(t),
		status: repoport.ApprovalStatus{
			Revision:        4,
			Generation:      3,
			ApprovalPresent: true,
		},
	}
	h.identity = authority.PublicationIdentity{
		OwnerID:    "owner",
		ComputerID: "computer",
	}
	h.approval = authority.Approval{
		OwnerID:      "owner",
		ComputerID:   "computer",
		Generation:   3,
		Capabilities: []authority.Capability{authority.List},
		ExpiresAt:    time.UnixMilli(1900000000000),
	}
	h.svc.activation.Revision = 1
	h.svc.known = &publication.Known{
		Publication: leasePublication,
		Approval:    h.approval.Clone(),
	}
	h.owner = func(int) (repoport.ApprovalStatus, *authority.Approval) { return h.status, &h.approval }
	return h
}

func (h *leasing) lease(t *testing.T) *lease {
	t.Helper()
	out, err := h.svc.lease(context.Background(), leasePublication)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLeaseIsTakenOnlyForTheCurrentReceipt(t *testing.T) {
	dead, cancel := context.WithCancel(context.Background())
	cancel()
	for name, take := range map[string]func(*leasing) (context.Context, identity.Publication){
		"nil context":  func(*leasing) (context.Context, identity.Publication) { return nil, leasePublication },
		"dead context": func(*leasing) (context.Context, identity.Publication) { return dead, leasePublication },
		"other receipt": func(*leasing) (context.Context, identity.Publication) {
			return context.Background(), identity.Publication{Fence: "1"}
		},
		"unknown": func(h *leasing) (context.Context, identity.Publication) {
			h.svc.unknown = true
			return context.Background(), leasePublication
		},
		"no record": func(h *leasing) (context.Context, identity.Publication) {
			h.svc.known = nil
			return context.Background(), leasePublication
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newLeasing(t)
			ctx, record := take(h)
			out, err := h.svc.Lease(ctx, record)
			// Only an unknown root keeps its refusal untyped.
			var unpublished *domain.PublicationRefusal
			if out != nil || !refusal.Is(err, workspace.Unavailable()) || errors.As(err, &unpublished) == (name == "unknown") || h.ownerReads != 0 {
				t.Fatal("lease taken", out, err)
			}
		})
	}
}

// readHeld reports a read hold without a write hold.
func readHeld(m *sync.RWMutex) bool {
	if m.TryLock() {
		m.Unlock()
		return false
	}
	if m.TryRLock() {
		m.RUnlock()
		return true
	}
	return false
}

// The lease holds the projection for reading over the Store read, then F and R
// over inspect, which gets its own copy and whose error is returned as it is.
func TestLeaseHoldsProjectionThenStoreThenFenceAndState(t *testing.T) {
	h := newLeasing(t)
	lease := h.lease(t)
	var store, inside [3]bool
	h.onOwner = func(context.Context) {
		store = [3]bool{readHeld(&h.projection), mutexHeld(&h.fence), mutexHeld(&h.state)}
	}
	refused := errors.New("refused by inspect")
	err := lease.WithCurrent(context.Background(), func(a *authority.Approval) error {
		inside = [3]bool{readHeld(&h.projection), mutexHeld(&h.fence), mutexHeld(&h.state)}
		a.Capabilities[0] = authority.Write
		return refused
	})
	if err != refused || h.approval.Capabilities[0] != authority.List {
		t.Fatal("inspect", err, h.approval)
	}
	if store != [3]bool{true, false, false} || inside != [3]bool{true, true, true} || readHeld(&h.projection) || mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("lock order", store, inside)
	}
}

// The Store revision minus the refresh count is fixed at the first use, so only
// acknowledged renewals move both without ending the lease.
func TestLeaseAcceptsOnlyAcknowledgedRenewals(t *testing.T) {
	h := newLeasing(t)
	h.status.Revision = 6
	lease := h.lease(t)
	inspect := func(*authority.Approval) error { return nil }
	for _, step := range []struct {
		revision  uint64
		refreshes uint64
		accepted  bool
	}{{6, 0, true}, {7, 1, true}, {8, 2, true}, {9, 2, false}, {8, 3, false}, {8, 2, true}} {
		h.status.Revision, h.svc.known.RefreshCount = step.revision, step.refreshes
		if err := lease.WithCurrent(context.Background(), inspect); (err == nil) != step.accepted {
			t.Fatal(step, err)
		}
	}
}

func TestLeaseRefusesEachCrossedFact(t *testing.T) {
	for name, change := range map[string]func(*leasing){
		"unknown":        func(h *leasing) { h.svc.unknown = true },
		"withdrawing":    func(h *leasing) { h.svc.bar() },
		"exhausted":      func(h *leasing) { h.svc.activation.Exhausted = true },
		"fence":          func(h *leasing) { h.svc.activation.Revision = 2 },
		"no record":      func(h *leasing) { h.svc.known = nil },
		"republished":    func(h *leasing) { h.svc.known.Publication.SettingsRevision = "9" },
		"absent":         func(h *leasing) { h.status.ApprovalPresent = false },
		"behind publish": func(h *leasing) { h.status.Revision = 3 },
		"nil approval": func(h *leasing) {
			h.owner = func(int) (repoport.ApprovalStatus, *authority.Approval) { return h.status, nil }
		},
		"owner":            func(h *leasing) { h.identity.OwnerID = "other" },
		"computer":         func(h *leasing) { h.identity.ComputerID = "other" },
		"generation":       func(h *leasing) { h.status.Generation = 4 },
		"policy":           func(h *leasing) { h.approval.Network = authority.ApprovedNetwork },
		"expiry":           func(h *leasing) { h.approval.ExpiresAt = h.approval.ExpiresAt.Add(time.Second) },
		"refresh overflow": func(h *leasing) { h.svc.known.RefreshCount = 5 },
	} {
		t.Run(name, func(t *testing.T) {
			h := newLeasing(t)
			lease := h.lease(t)
			change(h)
			if err := lease.WithCurrent(context.Background(), func(*authority.Approval) error { t.Fatal("inspected"); return nil }); !refusal.Is(err, workspace.Unavailable()) {
				t.Fatal("accepted", err)
			}
		})
	}
}

func TestLeaseRefusesBeforeTheStoreRead(t *testing.T) {
	dead, cancel := context.WithCancel(context.Background())
	cancel()
	inspect := func(*authority.Approval) error { t.Fatal("inspected"); return nil }
	for name, record := range map[string]identity.Publication{
		"zero fence":    {Fence: "0", StoreRevision: "4"},
		"bad fence":     {Fence: "x", StoreRevision: "4"},
		"zero revision": {Fence: "1", StoreRevision: "0"},
		"bad revision":  {Fence: "1", StoreRevision: "x"},
	} {
		h := newLeasing(t)
		h.svc.known.Publication = record
		out, err := h.svc.lease(context.Background(), record)
		if err != nil || !refusal.Is(out.WithCurrent(context.Background(), inspect), workspace.Unavailable()) || h.ownerReads != 0 {
			t.Fatal(name, "read", err, h.ownerReads)
		}
	}
	h := newLeasing(t)
	lease := h.lease(t)
	for _, err := range []error{lease.WithCurrent(nil, inspect), lease.WithCurrent(dead, inspect), lease.WithCurrent(context.Background(), nil)} {
		if !refusal.Is(err, workspace.Unavailable()) || h.ownerReads != 0 {
			t.Fatal("dead call read the Store", err)
		}
	}
	ctx, end := context.WithCancel(context.Background())
	h.onOwner = func(context.Context) { end() }
	if err := lease.WithCurrent(ctx, inspect); !refusal.Is(err, workspace.Unavailable()) || h.ownerReads != 1 {
		t.Fatal("ended context inspected", err)
	}
}

func TestWithdrawnReceiptCanBePinnedButCannotAuthorizeRefresh(t *testing.T) {
	h := newLeasing(t)
	ctx := t.Context()
	if _, err := h.svc.withdraw(); err != nil {
		t.Fatal(err)
	}
	if out, err := h.svc.Lease(ctx, leasePublication); err != nil || out == nil {
		t.Fatal("historical receipt", out, err)
	}
	s := Session[*Renewals]{
		Publications: h.svc,
	}
	if err := s.SettingsCurrent(ctx, leasePublication); err == nil || h.ownerReads != 0 {
		t.Fatal("withdrawn receipt reached refresh", err, h.ownerReads)
	}
}
