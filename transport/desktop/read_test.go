package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/store"
	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/pkg/fake"
)

type readWorkspace struct {
	result  store.ReadResponse
	err     error
	calls   int
	request store.ReadRequest
}

func (w *readWorkspace) Read(_ context.Context, r store.ReadRequest) (*store.ReadResponse, error) {
	w.calls++
	w.request = r
	if w.err != nil {
		return nil, w.err
	}
	return &w.result, nil
}

func (w *readWorkspace) AuthorizeReadDiagnostic(context.Context, store.ReadRequest) error { return nil }

func (w *readWorkspace) BindReadDiagnostic(_ store.ReadRequest, value store.ReadDiagnosticSnapshot) (string, error) {
	raw, err := json.Marshal(value)
	return fmt.Sprintf("%x", sha256.Sum256(raw)), err
}

// The service finds the policy at run time; a fixture that stops implementing it
// must stop compiling.
var _ store.ReadDiagnosticPolicy = (*readWorkspace)(nil)

func (w *readWorkspace) List(context.Context, store.ListRequest) (*store.ListResponse, error) {
	panic("not used")
}

func readContractFixture(t *testing.T) (*workspacect.Contract, *readWorkspace, *accessrepo.Repository, wire.ComputerReadRequest) {
	t.Helper()
	now := time.Date(2026, 10, 2, 20, 0, 0, 0, time.UTC)
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 17, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "workspace", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: now.Add(time.Hour)}
	grant, err := authority.Derive(approval, authority.Admission{AuthorityID: "authority", Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 9007199254740993}, ComputerID: "computer", ComputerGeneration: 17, Policy: authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "workspace", Root: "/disposable", Mode: authority.Subtree, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: now.Add(time.Hour)}}, now)
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{ParticipantID: "participant", Role: authority.Main, MutationOwnership: authority.NoOwnership})
	if err != nil {
		t.Fatal(err)
	}
	access := accessrepo.New()
	access.PutApproval(approval)
	access.PutParticipant(*participant)
	native := &readWorkspace{result: store.ReadResponse{Text: "🌊", Bytes: 4, SHA256: strings.Repeat("a", 64)}}
	contract := workspacect.New(workspacesvc.New(access, native, fake.Clock{At: now}))
	body := wire.ComputerReadRequest{OwnerId: "owner", SessionId: "session", TaskId: "task", TaskEpoch: "9007199254740993", ParticipantId: "participant", TurnId: "turn", Generation: "18446744073709551615", CallId: "call", WorkspaceId: "workspace", RelativePath: "note.md"}
	return contract, native, access, body
}

func invokeRead(t *testing.T, method Method, body any) *Outcome {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := method.Handle(context.Background(), Request{RequestID: "r", Body: data})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReadClassifiedRefusalCarriesOnlySafePair(t *testing.T) {
	for _, tc := range []struct {
		stage, reason string
		want          bool
	}{
		{"policy", "policy_denied", true},
		{"target", "link_not_supported", true},
		{"policy", "unsafe_root", false},
		{"target", "/private/path", false},
	} {
		out := readClassifiedRefusal(nil, &workspacect.Failure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Retry: "never", Stage: tc.stage, Reason: tc.reason})
		var result wire.ComputerReadRefusal
		if err := json.Unmarshal(out.Data, &result); err != nil || wire.Validate("ComputerReadRefusal", out.Data) != nil {
			t.Fatalf("invalid refusal: %s %v", out.Data, err)
		}
		if (result.Stage != nil) != tc.want || (result.Reason != nil) != tc.want || result.Retry != "never" {
			t.Fatalf("wrong diagnostic: %+v", result)
		}
		if tc.want && (*result.Stage != tc.stage || *result.Reason != tc.reason) {
			t.Fatalf("wrong values: %+v", result)
		}
	}
}

func TestDiagnosticAuthorizationUsesCurrentGrantWithoutNativeRead(t *testing.T) {
	contract, native, access, body := readContractFixture(t)
	method := ReadDiagnosticAuthorizationMethod(func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) { return contract, nil })
	if out := invokeRead(t, method, body); out.Status != "ok" || native.calls != 0 {
		t.Fatalf("authorization did not remain policy-only: %+v", out)
	}
	access.RevokeParticipant("participant")
	if out := invokeRead(t, method, body); out.Status != "refused" || native.calls != 0 {
		t.Fatalf("revoked authority disclosed: %+v", out)
	}
}
