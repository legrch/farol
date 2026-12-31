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

func contextContractFixture(t *testing.T) (*Contract, *contextContractNative, ContextRequest) {
	t.Helper()
	_, _, access, r := searchContractFixture(t)
	access.a.Capabilities = []authority.Capability{authority.List, authority.Read}
	access.p.Grant.Capabilities = []authority.Capability{authority.List, authority.Read}
	n := &contextContractNative{}
	service, err := workspacesvc.NewForExecution(access, n, fake.Clock{At: access.p.Grant.ExpiresAt.Add(-1e9)})
	if err != nil {
		t.Fatal(err)
	}
	return New(service), n, ContextRequest{OwnerID: r.OwnerID, SessionID: r.SessionID, TaskID: r.TaskID, TaskEpoch: r.TaskEpoch, ParticipantID: r.ParticipantID, TurnID: r.TurnID, Generation: r.Generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativePath: "."}
}

func TestContextAndInspectUseTheirOwnNativeChecksAndMapTheBinding(t *testing.T) {
	c, n, r := contextContractFixture(t)
	want := ContextResponse{OwnerID: r.OwnerID, SessionID: r.SessionID, TaskID: r.TaskID, TaskEpoch: r.TaskEpoch, ParticipantID: r.ParticipantID, TurnID: r.TurnID, Generation: r.Generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativePath: ".",
		Root: "/work", ApprovedRoot: Root{Path: "/work", Device: "1", Inode: "2"}, Scope: "subtree", WritableByOthers: true}
	out, err := c.Context(context.Background(), r)
	if err != nil || *out != want || n.lists != 1 || n.inspections != 0 {
		t.Fatal(out, err, n.lists, n.inspections)
	}
	out, err = c.Inspect(context.Background(), r)
	if err != nil || *out != want || n.lists != 1 || n.inspections != 1 {
		t.Fatal("inspect listed the directory", out, err, n.lists, n.inspections)
	}
	n.err = errors.New("private diagnostic")
	var failure *workspace.Failure
	if out, err = c.Context(context.Background(), r); out != nil || !errors.As(err, &failure) || failure.Code != "WORKSPACE_HELPER_FAILED" || failure.Retry != "never" {
		t.Fatal(out, err)
	}
}
