package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/fake"
)

// External policy/native doubles only; no filesystem evidence.
type contextContractNative struct {
	searchContractNative
	lists, inspections int
	readErr            error
}

func contextContractBinding(relative string) *store.DirectoryBinding {
	live := port.Root{Path: "/work", Device: "7", Inode: "8"}
	return &store.DirectoryBinding{Root: "/work", RelativePath: relative, ApprovedRoot: port.Root{Path: "/work", Device: "1", Inode: "2"}, Physical: live, ApprovedPhysical: live, WritableByOthers: true}
}
func (n *contextContractNative) List(_ context.Context, r store.ListRequest) (*store.ListResponse, error) {
	n.lists++
	return &store.ListResponse{Binding: contextContractBinding(r.RelativePath)}, n.err
}
func (n *contextContractNative) Inspect(_ context.Context, r store.ListRequest) (*store.DirectoryBinding, error) {
	n.inspections++
	return contextContractBinding(r.RelativePath), n.err
}
func (n *contextContractNative) Read(context.Context, store.ReadRequest) (*store.ReadResponse, error) {
	if n.readErr != nil {
		return nil, n.readErr
	}
	live := port.Root{Path: "/work", Device: "7", Inode: "8"}
	return &store.ReadResponse{Text: "rules", Bytes: 5, SHA256: "0000000000000000000000000000000000000000000000000000000000000000", Physical: live, ApprovedPhysical: live}, nil
}

func contextContractFixture(t *testing.T) (*Contract, *contextContractNative, SearchRequest) {
	t.Helper()
	_, _, access, r := searchContractFixture(t)
	access.a.Capabilities = []authority.Capability{authority.List, authority.Read}
	access.p.Grant.Capabilities = []authority.Capability{authority.List, authority.Read}
	n := &contextContractNative{}
	service, err := workspacesvc.For(workspacesvc.New(workspacesvc.Dependencies{Workspace: n, Clock: fake.Clock{At: access.p.Grant.ExpiresAt.Add(-1e9)}}), access)
	if err != nil {
		t.Fatal(err)
	}
	return New(service), n, r
}

func TestBootstrapMapsEveryInstructionVariantAndCompleteness(t *testing.T) {
	c, n, r := contextContractFixture(t)
	request := BootstrapRequest{OwnerID: r.OwnerID, SessionID: r.SessionID, TaskID: r.TaskID, TaskEpoch: r.TaskEpoch, ParticipantID: r.ParticipantID, TurnID: r.TurnID, Generation: r.Generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativeDirectory: "."}
	for _, test := range []struct {
		native   error
		want     Instruction
		complete bool
	}{
		{nil, ReadInstruction{RelativePath: "AGENTS.md", Text: "rules", Bytes: 5}, true},
		{authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace"), MissingInstruction{RelativePath: "AGENTS.md"}, true},
		{authority.Fail("WORKSPACE_NOT_TEXT", "native-workspace"), UnavailableInstruction{RelativePath: "AGENTS.md", Code: "WORKSPACE_NOT_TEXT"}, false},
	} {
		n.readErr = test.native
		out, err := c.Bootstrap(context.Background(), request)
		if err != nil || len(out.Instructions) != 1 || out.Instructions[0] != test.want || out.Complete != test.complete || out.Root != "/work" || out.ApprovedRoot != (Root{Path: "/work", Device: "1", Inode: "2"}) || out.CallID != r.CallID || out.Scope != "subtree" || out.Coverage == "" || out.Consistency == "" || out.Precedence == "" {
			t.Fatalf("%v: %+v %v", test.native, out, err)
		}
	}
	request.RelativeDirectory = "../outside"
	var failure *workspace.Failure
	if out, err := c.Bootstrap(context.Background(), request); out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_PATH_INVALID" {
		t.Fatal(out, err)
	}
}
