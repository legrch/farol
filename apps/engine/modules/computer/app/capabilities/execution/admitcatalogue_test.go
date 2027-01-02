package execution

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestEmptyCatalogueLeaseKeepsFixedBudgetAndNoCapabilities(t *testing.T) {
	f := emptyFixture(t)
	f.clock.advance(2 * time.Second) // Original outer TTL elapsed; current consent remains.
	lease, err := f.issuer.admitCatalogue(context.Background())
	if err != nil || lease == nil {
		t.Fatal(err)
	}
	if !lease.fixed.Participant().Grant.Policy.NoAccess() || lease.fixed.Participant().MutationOwnership != authority.NoOwnership || !lease.Deadline().Equal(f.clock.Now().Add(authority.OrdinaryExecutionLifetime)) {
		t.Fatal("catalogue changed permission or operation budget")
	}
	if err := observe(lease); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(authority.OrdinaryExecutionLifetime)
	refused(t, observe(lease), "AUTHORITY_EXPIRED")
	for _, kind := range []authority.Capability{authority.List, authority.Read, authority.Search, authority.Verify, authority.Write, authority.Shell, authority.NetworkUse} {
		value, err := f.issuer.Admit(context.Background(), kind)
		if value != nil {
			t.Fatalf("granted %s", kind)
		}
		refused(t, err, "AUTHORITY_CAPABILITY_DENIED")
	}
}

func TestEmptyCatalogueCurrentOwnerChangesWinAfterAdmission(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		change func(fixture)
	}{
		{"participant", "COMPUTER_PARTICIPANT_NOT_FOUND", func(f fixture) { f.access.RevokeParticipant("main") }},
		{"approval", "COMPUTER_APPROVAL_NOT_FOUND", func(f fixture) { f.access.RevokeApproval("computer") }},
		{"turn", "AUTHORITY_TASK_MISMATCH", func(f fixture) { f.tasks.update(func(b *authority.Binding) { b.TurnID = "other" }) }},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) { a := f.ceiling.Approval.Clone(); a.Generation++; f.access.PutApproval(a) }},
		{"expiry", "AUTHORITY_EXPIRED", func(f fixture) {
			a := f.ceiling.Approval.Clone()
			a.ExpiresAt = f.clock.Now().Add(-time.Millisecond)
			f.access.PutApproval(a)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := emptyFixture(t)
			lease, err := f.issuer.admitCatalogue(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			test.change(f)
			refused(t, observe(lease), test.code)
		})
	}
	f := emptyFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	value, err := f.issuer.admitCatalogue(ctx)
	if value != nil {
		t.Fatal("cancelled observation admitted")
	}
	refused(t, err, "WORKSPACE_REQUEST_CANCELLED")
}

func TestFullCatalogueWithoutFolders(t *testing.T) {
	for _, shell := range []bool{false, true} {
		f := emptyFixture(t)
		a, p := &f.ceiling.Approval, &f.ceiling.Participant
		a.Commands, a.Network, a.Capabilities = authority.FullCommands, authority.ApprovedNetwork, []authority.Capability{authority.Shell}
		p.Grant.Policy, p.MutationOwnership = connector.LaunchPolicy(*a, shell, false)
		f.access.PutApproval(*a)
		f.access.PutParticipant(*p)
		issuer, err := New(f.access, f.tasks, f.clock, f.ceiling)
		if err != nil {
			t.Fatal(err)
		}
		route := issuer
		lease, err := route.admitCatalogue(t.Context())
		if err != nil || lease == nil || observe(lease) != nil || lease.fixed.Participant().Grant.Policy.WithoutFolders() != shell {
			t.Fatal(shell, err)
		}
		for _, kind := range []authority.Capability{authority.List, authority.Read, authority.Search, authority.Verify, authority.Write} {
			value, err := route.Admit(t.Context(), kind)
			if value != nil {
				t.Fatal("granted", kind)
			}
			refused(t, err, "AUTHORITY_CAPABILITY_DENIED")
		}
		f.access.RevokeApproval(a.ComputerID)
		refused(t, observe(lease), "COMPUTER_APPROVAL_NOT_FOUND")
	}
}

// A verification's refused admission is no lease: a typed nil is not nil.
func TestSessionAdmitsAVerificationOnTheRouteOfTheSlot(t *testing.T) {
	refusal := errors.New("refresh refused")
	joined := 0
	route := &Capability{Renewal: admissionDouble(func(context.Context) error { joined++; return refusal })}
	if lease, err := route.AdmitCatalogue(context.Background()); lease != nil || err != refusal {
		t.Fatal("refused verification", lease, err)
	}
	if joined != 1 {
		t.Fatal("joins", joined)
	}
}
