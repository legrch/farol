package mutation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/fake"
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
func contractFixture(t *testing.T) (*Contract, *contractLease, *contractStore, *contractNative, ExecuteRequest) {
	t.Helper()
	now := time.Unix(1700000000, 0)
	b := peer.TaskBinding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1}, ParticipantID: "participant", TurnID: "turn"}
	lease := &contractLease{b: b, deadline: now.Add(15 * time.Second), p: authority.Participant{ParticipantID: "participant", MutationOwnership: authority.TaskOwnership, Grant: authority.Grant{Identity: b.Identity, ComputerID: "computer", ComputerGeneration: 7, Policy: authority.Policy{ExpiresAt: now.Add(15 * time.Second), Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/work", Mode: authority.Subtree, Access: authority.WriteAccess}}, Capabilities: []authority.Capability{authority.Write}}}}, a: authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 7, ExpiresAt: now.Add(time.Hour), Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "7", Inode: "2"}}}, Capabilities: []authority.Capability{authority.Write}}}
	journal := &contractStore{}
	hash := strings.Repeat("b", 64)
	native := &contractNative{receipt: &storeport.MutationReceipt{Operation: "edit", RelativePath: "note.md", Bytes: 3, Replacements: 1, BeforeSHA256: &hash, AfterSHA256: strings.Repeat("c", 64)}}
	service, err := app.NewForExecution("op", lease, journal, native, contractDigest{}, &sync.Mutex{}, fake.Clock{At: now})
	if err != nil {
		t.Fatal(err)
	}
	r := ExecuteRequest{OperationID: "op", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", Generation: 90, CallID: "call", WorkspaceID: "work", Operation: Edit{RelativePath: "note.md", ExpectedSHA256: hash, Edits: []TextEdit{{OldText: "old", NewText: "new"}}}}
	return New(service), lease, journal, native, r
}
func TestMutationContractDelegationAndCopyIsolation(t *testing.T) {
	c, _, store, native, r := contractFixture(t)
	out, err := c.Execute(context.Background(), r)
	if err != nil || out.Phase != "completed" || out.Receipt.Replacements != 1 || out.Generation != 90 || out.CallID != "call" {
		t.Fatalf("%#v %v", out, err)
	}
	*out.Receipt.BeforeSHA256 = "changed"
	native.receipt.AfterSHA256 = "changed"
	r.CallID = "next"
	out, err = c.Execute(context.Background(), r)
	if err != nil || *out.Receipt.BeforeSHA256 != strings.Repeat("b", 64) || out.Receipt.AfterSHA256 != strings.Repeat("c", 64) || out.CallID != "next" || native.calls != 1 || store.save != 1 {
		t.Fatalf("copy/replay %#v %v", out, err)
	}
}
func TestMutationContractUnknownClosedFailureAndNil(t *testing.T) {
	c, lease, _, native, r := contractFixture(t)
	native.err = errors.New("private raw failure")
	native.receipt = nil
	out, err := c.Execute(context.Background(), r)
	if err != nil || out.Phase != "outcome_unknown" || out.Failure.Retry != "never" || out.Failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatalf("%#v %v", out, err)
	}
	lease.fail = true
	out, err = c.Execute(context.Background(), r)
	var failure *Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || failure.Retry != "never" {
		t.Fatal(err)
	}
	err = boundary(authority.Fail("PRIVATE_ERROR", "private-source"))
	if !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatal("unclassified diagnostics exposed")
	}
	var absent *Contract
	out, err = absent.Execute(context.Background(), r)
	if out != nil || err == nil {
		t.Fatal("nil contract accepted")
	}
}

func TestExecuteAndReadShapesKeepTheirBytes(t *testing.T) {
	before := "b"
	header := CheckRequest{OperationID: "o", OwnerID: "w", SessionID: "s", TaskID: "t", TaskEpoch: 1, ParticipantID: "p", TurnID: "u", Generation: 2, CallID: "c", WorkspaceID: "k", Operation: Write{RelativePath: "a", Content: "x"}}
	const request = `{"OperationID":"o","OwnerID":"w","SessionID":"s","TaskID":"t","TaskEpoch":1,"ParticipantID":"p","TurnID":"u","Generation":2,"CallID":"c","WorkspaceID":"k","Operation":{"RelativePath":"a","Content":"x","ExpectedSHA256":null}}`
	execute := ExecuteResponse{OperationID: "o", WorkspaceID: "k", CallID: "c", TurnID: "u", Generation: 2, Phase: "completed", Publication: "durable",
		Receipt: &Receipt{Operation: "edit", RelativePath: "a", Bytes: 3, Replacements: 1, BeforeSHA256: &before, AfterSHA256: "a"},
		Failure: &OutcomeFailure{Code: "C", Source: "S", Retry: "never"}}
	const response = `{"OperationID":"o","WorkspaceID":"k","CallID":"c","TurnID":"u","Generation":2,"Phase":"completed","Publication":"durable","Receipt":{"Operation":"edit","RelativePath":"a","Bytes":3,"Replacements":1,"BeforeSHA256":"b","AfterSHA256":"a"},"Failure":{"Code":"C","Source":"S","Retry":"never"}}`
	for _, shape := range []struct {
		value any
		want  string
	}{{ExecuteRequest(header), request}, {ReadRequest(header), request}, {execute, response}, {ReadResponse(execute), response}} {
		if raw, err := json.Marshal(shape.value); err != nil || string(raw) != shape.want {
			t.Fatalf("%T %v\n%s", shape.value, err, raw)
		}
	}
}
