package publication

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

var leasePublication = connector.Publication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3"}

// leasing is a harness with one published record at fence 1 and an owner read
// that answers with the status and approval it holds.
type leasing struct {
	*harness
	status   repo.ApprovalStatus
	approval authority.Approval
}

func newLeasing(t *testing.T) *leasing {
	t.Helper()
	h := &leasing{harness: newHarness(t), status: repo.ApprovalStatus{Revision: 4, Generation: 3, ApprovalPresent: true}}
	h.identity = authority.PublicationIdentity{OwnerID: "owner", ComputerID: "computer"}
	h.approval = authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3,
		Capabilities: []authority.Capability{authority.List}, ExpiresAt: time.UnixMilli(1900000000000)}
	h.svc.revision = 1
	h.svc.known = &Known{Publication: leasePublication, Approval: h.approval.Clone()}
	h.owner = func(int) (repo.ApprovalStatus, *authority.Approval) { return h.status, &h.approval }
	return h
}

func (h *leasing) lease(t *testing.T) *Lease {
	t.Helper()
	out, err := h.svc.Lease(context.Background(), LeaseQuery{Publication: leasePublication})
	if err != nil {
		t.Fatal(err)
	}
	return out.Lease
}

func TestLeaseIsTakenOnlyForTheCurrentReceipt(t *testing.T) {
	dead, cancel := context.WithCancel(context.Background())
	cancel()
	for name, take := range map[string]func(*leasing) (context.Context, connector.Publication){
		"nil context":  func(*leasing) (context.Context, connector.Publication) { return nil, leasePublication },
		"dead context": func(*leasing) (context.Context, connector.Publication) { return dead, leasePublication },
		"other receipt": func(*leasing) (context.Context, connector.Publication) {
			return context.Background(), connector.Publication{Fence: "1"}
		},
		"unknown": func(h *leasing) (context.Context, connector.Publication) {
			h.svc.unknown = true
			return context.Background(), leasePublication
		},
		"no record": func(h *leasing) (context.Context, connector.Publication) {
			h.svc.known = nil
			return context.Background(), leasePublication
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newLeasing(t)
			ctx, publication := take(h)
			out, err := h.svc.Lease(ctx, LeaseQuery{Publication: publication})
			// Only an unknown root keeps its refusal untyped.
			var refusal *Refusal
			if out != nil || !errors.Is(err, errUnavailable) || errors.As(err, &refusal) == (name == "unknown") || h.ownerReads != 0 {
				t.Fatal("lease taken", out, err)
			}
		})
	}
}

func TestPublishedIsOnlyTheRecordInForceAtTheGeneration(t *testing.T) {
	ctx := context.Background()
	out, err := newLeasing(t).svc.Published(ctx, PublishedQuery{Generation: 3})
	if err != nil || out.Publication != leasePublication {
		t.Fatal(out, err)
	}
	// A start asks it by the generation alone.
	if found, err := Borrow(newLeasing(t).svc).Acknowledged(ctx, 3); err != nil || found != leasePublication {
		t.Fatal(found, err)
	}
	dead, cancel := context.WithCancel(ctx)
	cancel()
	for name, change := range map[string]func(*leasing) (context.Context, uint64){
		"another generation": func(*leasing) (context.Context, uint64) { return ctx, 4 },
		"withdrawn": func(h *leasing) (context.Context, uint64) {
			if _, err := h.svc.Withdraw(ctx, WithdrawCommand{}); err != nil {
				t.Fatal(err)
			}
			return ctx, 3
		},
		"no record": func(h *leasing) (context.Context, uint64) { h.svc.known = nil; return ctx, 3 },
		"exhausted": func(h *leasing) (context.Context, uint64) { h.svc.exhausted = true; return ctx, 3 },
		"unknown":   func(h *leasing) (context.Context, uint64) { h.svc.unknown = true; return ctx, 3 },
		"ended":     func(*leasing) (context.Context, uint64) { return dead, 3 },
		"no context": func(*leasing) (context.Context, uint64) {
			return nil, 3
		},
	} {
		h := newLeasing(t)
		asked, generation := change(h)
		out, err := h.svc.Published(asked, PublishedQuery{Generation: generation})
		var refusal *Refusal
		var uncertain *Uncertain
		if out != nil || !errors.Is(err, errUnavailable) || errors.As(err, &refusal) == (name == "unknown") ||
			errors.As(err, &uncertain) != (name == "unknown") || h.ownerReads != 0 {
			t.Error(name, out, err)
		}
		found, asOne := Borrow(h.svc).Acknowledged(asked, generation)
		if found != (connector.Publication{}) || asOne == nil || asOne.Error() != err.Error() || h.ownerReads != 0 {
			t.Error(name, found, asOne)
		}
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
		revision, refreshes uint64
		accepted            bool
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
		"exhausted":      func(h *leasing) { h.svc.exhausted = true },
		"fence":          func(h *leasing) { h.svc.revision = 2 },
		"no record":      func(h *leasing) { h.svc.known = nil },
		"republished":    func(h *leasing) { h.svc.known.Publication.SettingsRevision = "9" },
		"absent":         func(h *leasing) { h.status.ApprovalPresent = false },
		"behind publish": func(h *leasing) { h.status.Revision = 3 },
		"nil approval": func(h *leasing) {
			h.owner = func(int) (repo.ApprovalStatus, *authority.Approval) { return h.status, nil }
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
			if err := lease.WithCurrent(context.Background(), func(*authority.Approval) error { t.Fatal("inspected"); return nil }); err != errUnavailable {
				t.Fatal("accepted", err)
			}
		})
	}
}

func TestLeaseRefusesBeforeTheStoreRead(t *testing.T) {
	dead, cancel := context.WithCancel(context.Background())
	cancel()
	inspect := func(*authority.Approval) error { t.Fatal("inspected"); return nil }
	for name, publication := range map[string]connector.Publication{
		"zero fence":    {Fence: "0", StoreRevision: "4"},
		"bad fence":     {Fence: "x", StoreRevision: "4"},
		"zero revision": {Fence: "1", StoreRevision: "0"},
		"bad revision":  {Fence: "1", StoreRevision: "x"},
	} {
		h := newLeasing(t)
		h.svc.known.Publication = publication
		out, err := h.svc.Lease(context.Background(), LeaseQuery{Publication: publication})
		if err != nil || out.Lease.WithCurrent(context.Background(), inspect) != errUnavailable || h.ownerReads != 0 {
			t.Fatal(name, "read", err, h.ownerReads)
		}
	}
	h := newLeasing(t)
	lease := h.lease(t)
	for _, err := range []error{lease.WithCurrent(nil, inspect), lease.WithCurrent(dead, inspect), lease.WithCurrent(context.Background(), nil)} {
		if err != errUnavailable || h.ownerReads != 0 {
			t.Fatal("dead call read the Store", err)
		}
	}
	ctx, end := context.WithCancel(context.Background())
	h.onOwner = func(context.Context) { end() }
	if err := lease.WithCurrent(ctx, inspect); err != errUnavailable || h.ownerReads != 1 {
		t.Fatal("ended context inspected", err)
	}
}
