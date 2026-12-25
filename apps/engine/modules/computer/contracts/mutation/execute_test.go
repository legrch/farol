package mutation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Contract fixtures are injected and in-process, not wire/native/live evidence.
type contractLease struct {
	b        peer.TaskBinding
	p        authority.Participant
	a        authority.Approval
	deadline time.Time
	fail     bool
}

func (l *contractLease) Binding() peer.TaskBinding { return l.b }
func (l *contractLease) Deadline() time.Time       { return l.deadline }
func (l *contractLease) WithSnapshot(_ context.Context, _ string, f func(port.AccessSnapshot) error) error {
	if l.fail {
		return errors.New("private native diagnostic")
	}
	p, a := l.p.Clone(), l.a.Clone()
	return f(port.AccessSnapshot{Participant: &p, Approval: &a})
}

type contractStore struct {
	record            *domain.State
	admit, save, load int
}

func (j *contractStore) Admit(_ context.Context, r *domain.State) (repo.MutationAdmission, error) {
	j.admit++
	if j.record != nil {
		copy := j.record.Clone()
		return repo.MutationAdmission{Status: repo.MutationExisting, Record: &copy}, nil
	}
	copy := r.Clone()
	j.record = &copy
	out := copy.Clone()
	return repo.MutationAdmission{Status: repo.MutationAdmitted, Record: &out}, nil
}
func (j *contractStore) Save(_ context.Context, r *domain.State) error {
	j.save++
	copy := r.Clone()
	j.record = &copy
	return nil
}
func (j *contractStore) Load(_ context.Context, _ domain.Identity) (*domain.State, error) {
	j.load++
	if j.record == nil {
		return nil, nil
	}
	copy := j.record.Clone()
	return &copy, nil
}

type contractDigest struct{}

func (contractDigest) RequestSize(client.MutationDigestInput) (int, error) { return 0, nil }

func (contractDigest) Digest(client.MutationDigestInput) (string, error) {
	return strings.Repeat("a", 64), nil
}

type contractNative struct {
	calls   int
	receipt *storeport.MutationReceipt
	err     error
}

func (n *contractNative) Mutate(ctx context.Context, r storeport.MutationRequest) (*storeport.MutationReceipt, error) {
	n.calls++
	if err := r.BeforePublish(ctx); err != nil {
		return nil, err
	}
	return n.receipt, n.err
}
func contractFixture() (*contractLease, *contractStore, *contractNative, ConnectorRequest) {
	now := time.Unix(1700000000, 0)
	b := peer.TaskBinding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1}, ParticipantID: "participant", TurnID: "turn"}
	lease := &contractLease{b: b, deadline: now.Add(15 * time.Second), p: authority.Participant{ParticipantID: "participant", MutationOwnership: authority.TaskOwnership, Grant: authority.Grant{Identity: b.Identity, ComputerID: "computer", ComputerGeneration: 7, Policy: authority.Policy{ExpiresAt: now.Add(15 * time.Second), Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/work", Mode: authority.Subtree, Access: authority.WriteAccess}}, Capabilities: []authority.Capability{authority.Write}}}}, a: authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 7, ExpiresAt: now.Add(time.Hour), Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "7", Inode: "2"}}}, Capabilities: []authority.Capability{authority.Write}}}
	journal := &contractStore{}
	hash := strings.Repeat("b", 64)
	native := &contractNative{receipt: &storeport.MutationReceipt{Operation: "edit", RelativePath: "note.md", Bytes: 3, Replacements: 1, BeforeSHA256: &hash, AfterSHA256: strings.Repeat("c", 64)}}
	return lease, journal, native, ConnectorRequest{WorkspaceID: "work", Operation: Edit{RelativePath: "note.md", ExpectedSHA256: hash, Edits: []TextEdit{{OldText: "old", NewText: "new"}}}}
}

func TestBoundaryHidesUnclassifiedDiagnostics(t *testing.T) {
	var failure *Failure
	for _, err := range []error{nil, errors.New("private raw failure"), authority.Fail("PRIVATE_ERROR", "private-source")} {
		if !errors.As(boundary(err), &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || failure.Source != "operation-store" || failure.Retry != "never" {
			t.Fatal("unclassified diagnostics exposed", failure)
		}
	}
	if !errors.As(boundary(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")), &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || failure.Retry != "never" {
		t.Fatal("classified refusal lost", failure)
	}
}
