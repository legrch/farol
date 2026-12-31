package publication

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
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
	if _, err := h.svc.Withdraw(); err != nil {
		t.Fatal(err)
	}
	h.now = renewalNow
	h.identity = authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	stored := renewalApproval(renewalNow.Add(time.Minute))
	h.svc.known = &publication.Known{Publication: identity.Publication{Fence: "1", PublishOperationID: "publication"}, Approval: stored.Clone(), Renewable: true}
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

type attachmentGate struct {
	Gate
	beforeUnlock func()
}

func (g attachmentGate) Unlock() {
	g.beforeUnlock()
	g.Gate.Unlock()
}

func TestAttachAndDetachKeepOneRenewal(t *testing.T) {
	h := newHarness(t)
	session := Session[*Renewals]{Publications: h.svc, Slot: func(slot *Renewals) *Renewals { return slot }}
	older, newer := &Renewals{Built: &Renewal{}}, &Renewals{Built: &Renewal{}}
	recorded := false
	h.svc.state = attachmentGate{&h.state, func() {
		recorded = mutexHeld(&h.state) && h.svc.renewal == older.Built && older.Renewal == older.Built
	}}
	session.AttachRenewal(older)
	h.svc.state = &h.state
	if !recorded {
		t.Fatal("attach")
	}
	session.AttachRenewal(newer)
	session.DetachRenewal(older)
	if h.svc.renewal != newer.Built || newer.Renewal != newer.Built {
		t.Fatal("a stale slot detached a newer renewal")
	}
	session.DetachRenewal(newer)
	if h.svc.renewal != nil {
		t.Fatal("detach")
	}
	session.AttachRenewal(older)
	older.Built = nil
	session.AttachRenewal(older)
	if h.svc.renewal != nil || older.Renewal != nil {
		t.Fatal("a nil renewal did not detach")
	}
}

// P10b pin. The root renewal scope is one pointer. Attach makes the started
// slot's built scope the root's and the slot's; Detach clears it only when
// the closing slot's own scope is still the root's, so a stale slot never
// clears a newer one, and a nil slot changes nothing.
func TestConnectorRenewalAttachAndDetachKeepOneRootScope(t *testing.T) {
	h := newHarness(t)
	s := Session[*Renewals]{Publications: h.svc, Slot: func(slot *Renewals) *Renewals { return slot }}
	older, newer := &Renewals{Built: &Renewal{}}, &Renewals{Built: &Renewal{}}
	s.AttachRenewal(older)
	if h.svc.renewal != older.Built || older.Renewal != older.Built {
		t.Fatal("attach")
	}
	s.AttachRenewal(newer)
	if h.svc.renewal != newer.Built || newer.Renewal != newer.Built || older.Renewal != older.Built {
		t.Fatal("second attach")
	}
	s.DetachRenewal(older)
	s.DetachRenewal(nil)
	if h.svc.renewal != newer.Built {
		t.Fatal("a stale or nil slot detached the current scope")
	}
	s.DetachRenewal(newer)
	if h.svc.renewal != nil {
		t.Fatal("the current slot did not detach its scope")
	}
}

func TestCallbacksReportUncertaintyWithoutRetry(t *testing.T) {
	for _, attached := range []bool{false, true} {
		root := newLeasing(t).svc
		root.unknown = true
		renew := For(root, nil).BeforeAdmission
		if attached {
			renew = root.Refresh
		}
		var uncertain *domain.PublicationUncertain
		if err := renew(t.Context()); !errors.As(err, &uncertain) {
			t.Fatal(attached, err)
		}
	}
}
