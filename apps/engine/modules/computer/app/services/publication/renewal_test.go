package publication

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

var renewalNow = time.UnixMilli(1_700_000_000_000)

func renewalApproval(expires time.Time) authority.Approval {
	return authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, FilePolicy: authority.RootScopedFiles,
		Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: expires}
}

// renewable is a root with one renewable publication at fence 1 whose
// stored approval expires within the refresh lead time. The owner reads
// return the stored approval, then the renewed one at the next revision.
func renewable(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	if _, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
		t.Fatal(err)
	}
	h.now = renewalNow
	h.identity = authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	stored := renewalApproval(renewalNow.Add(time.Minute))
	h.svc.known = &rules.Known{Publication: wire.Publication{Fence: "1", PublishOperationID: "publication"}, Approval: stored.Clone(), Renewable: true}
	h.owner = func(read int) (repo.ApprovalStatus, *authority.Approval) {
		if read == 1 {
			copy := stored.Clone()
			return repo.ApprovalStatus{Revision: 4, Generation: 3, ApprovalPresent: true}, &copy
		}
		renewed := h.renewed[len(h.renewed)-1].Clone()
		return repo.ApprovalStatus{Revision: 5, Generation: 3, ApprovalPresent: true}, &renewed
	}
	return h
}

func (s *slot) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	s.calls++
	// The concrete host guard holds F, then R, across the inspection.
	s.h.fence.Lock()
	defer s.h.fence.Unlock()
	s.h.state.Lock()
	defer s.h.state.Unlock()
	return inspect(s.binding)
}

func (a attachingTimers) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	a.attach()
	return a.Timers.Timer(d)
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

func (g announcedProjection) Lock() {
	close(g.entering)
	g.RWMutex.Lock()
}

func (g loggedGate) Lock() {
	g.RWGate.Lock()
	*g.log = append(*g.log, "+"+g.name)
}

func (g loggedGate) Unlock() {
	*g.log = append(*g.log, "-"+g.name)
	g.RWGate.Unlock()
}

func TestCallbacksReportUncertaintyWithoutRetry(t *testing.T) {
	for _, attached := range []bool{false, true} {
		root := newLeasing(t).svc
		root.unknown = true
		renew := For(root, nil).BeforeAdmission
		if attached {
			renew = Attached(root)
		}
		var uncertain *rules.Uncertain
		if err := renew(t.Context()); !errors.As(err, &uncertain) {
			t.Fatal(attached, err)
		}
	}
}
