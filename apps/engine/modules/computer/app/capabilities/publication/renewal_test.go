package publication

import (
	"context"
	"errors"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

var renewalNow = time.UnixMilli(1_700_000_000_000)

func renewalApproval(expires time.Time) authority.Approval {
	return authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
		FilePolicy: authority.RootScopedFiles,
		Network:    authority.NoNetwork,
		Commands:   authority.NoCommands,
		ExpiresAt:  expires,
	}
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
	h.identity = authority.PublicationIdentity{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		ComputerID:        "computer",
	}
	stored := renewalApproval(renewalNow.Add(time.Minute))
	h.svc.known = &publication.Known{
		Publication: identity.Publication{
			Fence:              "1",
			PublishOperationID: "publication",
		},
		Approval:  stored.Clone(),
		Renewable: true,
	}
	h.owner = func(read int) (repoport.ApprovalStatus, *authority.Approval) {
		if read == 1 {
			copy := stored.Clone()
			return repoport.ApprovalStatus{
				Revision:        4,
				Generation:      3,
				ApprovalPresent: true,
			}, &copy
		}
		renewed := h.renewed[len(h.renewed)-1].Clone()
		return repoport.ApprovalStatus{
			Revision:        5,
			Generation:      3,
			ApprovalPresent: true,
		}, &renewed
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
	session := Session[*Renewals]{
		Publications: h.svc,
		Slot:         func(slot *Renewals) *Renewals { return slot },
	}
	older, newer := builtSlot(identity.ChatGPT), builtSlot(identity.ChatGPT)
	recorded := false
	h.svc.state = attachmentGate{&h.state, func() {
		recorded = mutexHeld(&h.state) && h.svc.renewals.get(identity.ChatGPT) == older.Built && older.Renewal == older.Built
	}}
	session.AttachRenewal(older)
	h.svc.state = &h.state
	if !recorded {
		t.Fatal("attach")
	}
	session.AttachRenewal(newer)
	session.DetachRenewal(older)
	if h.svc.renewals.get(identity.ChatGPT) != newer.Built || newer.Renewal != newer.Built {
		t.Fatal("a stale slot detached a newer renewal")
	}
	session.DetachRenewal(newer)
	if h.svc.renewals.get(identity.ChatGPT) != nil {
		t.Fatal("detach")
	}
	session.AttachRenewal(older)
	older.Built = nil
	session.AttachRenewal(older)
	if h.svc.renewals.get(identity.ChatGPT) != nil || older.Renewal != nil {
		t.Fatal("a nil renewal did not detach")
	}
}

func builtSlot(client identity.Client) *Renewals {
	return &Renewals{Built: &Renewal{Host: connector.Host{Client: client}}}
}

func TestBothClientsKeepTheirRenewals(t *testing.T) {
	h, chat, owner := attached(t)
	session := Session[*Renewals]{
		Publications: h.svc,
		Slot:         func(slot *Renewals) *Renewals { return slot },
	}
	first := &Renewals{Built: chat}
	claude := *chat
	claude.Host.Client = identity.ClaudeLocal
	local := &Renewals{Built: &claude}
	session.AttachRenewal(first)
	session.AttachRenewal(local)
	if err := For(h.svc, chat).BeforeAdmission(t.Context()); err != nil || owner.calls != 4 {
		t.Fatal("second client displaced the first", err, owner.calls)
	}
	session.DetachRenewal(first)
	if h.svc.renewals.get(identity.ChatGPT) != nil || h.svc.renewals.get(identity.ClaudeLocal) != &claude {
		t.Fatal("detach cleared the wrong client's renewal")
	}
}

func TestStaleDetachKeepsReplacementAcrossClients(t *testing.T) {
	h, chat, _ := attached(t)
	session := Session[*Renewals]{
		Publications: h.svc,
		Slot:         func(slot *Renewals) *Renewals { return slot },
	}
	older := &Renewals{Built: chat}
	replacement := *chat
	newer := &Renewals{Built: &replacement}
	session.AttachRenewal(older)
	session.AttachRenewal(newer)
	local := builtSlot(identity.ClaudeLocal)
	session.AttachRenewal(local)
	session.DetachRenewal(older)
	if err := session.Renew(t.Context(), newer); err != nil || h.svc.renewals.get(identity.ClaudeLocal) != local.Built {
		t.Fatal("stale detach displaced a current slot", err)
	}
}

func TestInvalidClientCannotAttach(t *testing.T) {
	h, chat, _ := attached(t)
	session := Session[*Renewals]{
		Publications: h.svc,
		Slot:         func(slot *Renewals) *Renewals { return slot },
	}
	invalid := builtSlot("unknown")
	session.AttachRenewal(invalid)
	if invalid.Renewal != nil || For(h.svc, chat).BeforeAdmission(t.Context()) != nil {
		t.Fatal("invalid client attached or displaced a valid renewal")
	}
}

func TestCallbacksReportUncertaintyWithoutRetry(t *testing.T) {
	for _, owner := range []bool{false, true} {
		root := newLeasing(t).svc
		root.unknown = true
		renew := For(root, nil).BeforeAdmission
		if owner {
			renew = root.Refresh
		}
		var uncertain *domain.PublicationUncertain
		if err := renew(t.Context()); !errors.As(err, &uncertain) {
			t.Fatal(owner, err)
		}
	}
}
