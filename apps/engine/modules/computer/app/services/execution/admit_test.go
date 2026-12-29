package execution_test

import (
	"context"
	"errors"
	"testing"
	"time"

	executionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestOuterExpiryDoesNotStopAdmittedExecution(t *testing.T) {
	f := newFixture(t)
	l := lease(t, f, authority.Read)
	f.clock.advance(2 * time.Second)
	if err := observe(l); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(13 * time.Second)
	refused(t, observe(l), "AUTHORITY_EXPIRED")
}

func TestAllCurrentChangesWinBeforeAndAfterLeaseAdmission(t *testing.T) {
	changes := []struct {
		name, code string
		change     func(fixture)
	}{
		{"task revoke", "AUTHORITY_TASK_MISMATCH", func(f fixture) { f.tasks.binding = nil }},
		{"task unavailable", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", func(f fixture) { f.tasks.err = errors.New("private") }},
		{"turn changed", "AUTHORITY_TASK_MISMATCH", func(f fixture) { f.tasks.update(func(b *authority.Binding) { b.TurnID = "other" }) }},
		{"identity changed", "AUTHORITY_TASK_MISMATCH", func(f fixture) { f.tasks.update(func(b *authority.Binding) { b.TaskEpoch++ }) }},
		{"binding participant", "AUTHORITY_TASK_MISMATCH", func(f fixture) { f.tasks.update(func(b *authority.Binding) { b.ParticipantID = "other" }) }},
		{"participant revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", func(f fixture) { f.access.RevokeParticipant("main") }},
		{"approval revoke", "COMPUTER_APPROVAL_NOT_FOUND", func(f fixture) { f.access.RevokeApproval("computer") }},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) { a := f.ceiling.Approval.Clone(); a.Generation++; f.access.PutApproval(a) }},
		{"owner", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) { a := f.ceiling.Approval.Clone(); a.OwnerID = "other"; f.access.PutApproval(a) }},
		{"root", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) { a := f.ceiling.Approval.Clone(); a.Workspaces[0].Root = "/"; f.access.PutApproval(a) }},
		{"root inode", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) {
			a := f.ceiling.Approval.Clone()
			a.Workspaces[0].RootIdentity.Inode = "other"
			f.access.PutApproval(a)
		}},
		{"additional root", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) {
			a := f.ceiling.Approval.Clone()
			a.Workspaces = append(a.Workspaces, authority.ApprovedWorkspace{WorkspaceID: "other", Root: "/other", Access: authority.ReadAccess})
			f.access.PutApproval(a)
		}},
		{"exclusion", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) {
			a := f.ceiling.Approval.Clone()
			a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
			f.access.PutApproval(a)
		}},
		{"capability", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) { a := f.ceiling.Approval.Clone(); a.Capabilities = nil; f.access.PutApproval(a) }},
		{"network", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) {
			a := f.ceiling.Approval.Clone()
			a.Network = authority.ApprovedNetwork
			f.access.PutApproval(a)
		}},
		{"commands", "AUTHORITY_COMPUTER_MISMATCH", func(f fixture) {
			a := f.ceiling.Approval.Clone()
			a.Commands = authority.NoCommands
			f.access.PutApproval(a)
		}},
		{"lineage", "AUTHORITY_TASK_MISMATCH", func(f fixture) {
			p := f.ceiling.Participant.Clone()
			p.ParentParticipantID = "other"
			f.access.PutParticipant(p)
		}},
		{"authority replacement", "AUTHORITY_TASK_MISMATCH", func(f fixture) {
			p := f.ceiling.Participant.Clone()
			p.Grant.AuthorityID = "other"
			f.access.PutParticipant(p)
		}},
		{"participant ceiling", "AUTHORITY_TASK_MISMATCH", func(f fixture) {
			p := f.ceiling.Participant.Clone()
			p.Grant.Workspaces[0].Root = "/"
			f.access.PutParticipant(p)
		}},
		{"participant exclusion", "AUTHORITY_TASK_MISMATCH", func(f fixture) {
			p := f.ceiling.Participant.Clone()
			p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private", RestrictionSource: authority.OwnerRestrictionSource}}
			f.access.PutParticipant(p)
		}},
	}
	for _, test := range changes {
		for _, after := range []bool{false, true} {
			t.Run(test.name+map[bool]string{false: " before", true: " after"}[after], func(t *testing.T) {
				f := newFixture(t)
				var l *executionsvc.Lease
				if after {
					l = lease(t, f, authority.Read)
				}
				test.change(f)
				if after {
					refused(t, observe(l), test.code)
				} else {
					out, err := admitLease(context.Background(), f.service, authority.Read)
					// A trusted new turn can admit new work; it cannot extend the old lease.
					if test.name == "turn changed" {
						if out == nil || err != nil {
							t.Fatal(err)
						}
						return
					}
					if out != nil {
						t.Fatal("refused lease issued")
					}
					refused(t, err, test.code)
				}
			})
		}
	}
}

func TestEmptyCatalogueLeaseKeepsFixedBudgetAndNoCapabilities(t *testing.T) {
	f := emptyFixture(t)
	f.clock.advance(2 * time.Second) // Original outer TTL elapsed; current consent remains.
	lease, err := admitCatalogue(f.service, context.Background())
	if err != nil || lease == nil {
		t.Fatal(err)
	}
	if !lease.Participant().Grant.Policy.NoAccess() || lease.Participant().MutationOwnership != authority.NoOwnership || !lease.Deadline().Equal(f.clock.Now().Add(authority.OrdinaryExecutionLifetime)) {
		t.Fatal("catalogue changed permission or operation budget")
	}
	if err := observe(lease); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(authority.OrdinaryExecutionLifetime)
	refused(t, observe(lease), "AUTHORITY_EXPIRED")
	for _, kind := range []authority.Capability{authority.List, authority.Read, authority.Search, authority.Verify, authority.Write, authority.Shell, authority.NetworkUse} {
		value, err := f.service.Admit(context.Background(), executionsvc.AdmitQuery{Kind: kind})
		if value != nil {
			t.Fatalf("granted %s", kind)
		}
		refused(t, err, "AUTHORITY_CAPABILITY_DENIED")
	}
}
