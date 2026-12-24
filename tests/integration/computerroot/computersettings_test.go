package computerroot_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	"github.com/legrch/farol/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
)

// Real root/application/contract with controlled authority and native ports.
// No Chat service, participants, native filesystem or provider is constructed.
type settingsStoreFixture struct {
	*chatComputerStore
	after func()
}

func (s *settingsStoreFixture) WithOwnerApproval(ctx context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := s.approval.Clone()
	err := inspect(accessrepo.Status{Revision: s.revision, Generation: a.Generation, ApprovalPresent: true}, &a)
	if s.after != nil {
		s.after()
	}
	return err
}

type settingsNativeFixture struct {
	calls    int
	writable bool
	after    func()
}

func (*settingsNativeFixture) Read(context.Context, computerstore.ReadRequest) (*computerstore.ReadResponse, error) {
	return nil, errors.New("unexpected read")
}

func (n *settingsNativeFixture) List(_ context.Context, request computerstore.ListRequest) (*computerstore.ListResponse, error) {
	n.calls++
	if n.after != nil {
		n.after()
	}
	return &computerstore.ListResponse{Binding: &computerstore.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: testWitness, ApprovedPhysical: testWitness}, Entries: []string{"note.md", "folder/"}}, nil
}

// The inspection of a root also reads its Git layout; this folder has none.
func (n *settingsNativeFixture) GitMetadata(context.Context, port.Root, bool) (*computerstore.GitMetadata, error) {
	return nil, nil
}

func (n *settingsNativeFixture) Inspect(_ context.Context, request computerstore.ListRequest) (*computerstore.DirectoryBinding, error) {
	n.calls++
	if n.after != nil {
		n.after()
	}
	return &computerstore.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: testWitness, ApprovedPhysical: testWitness, WritableByOthers: n.writable}, nil
}

func settingsFixture(t *testing.T) (*ComputerIngress, *settingsStoreFixture, *settingsNativeFixture, wire.ComputerSettingsListRequest) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	a := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	store := &settingsStoreFixture{chatComputerStore: &chatComputerStore{Repository: accessrepo.New(), approval: a.Clone(), clock: clock, revision: 4}}
	native := &settingsNativeFixture{}
	publication := wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}
	root := withKnown(withClaims(&ComputerIngress{store: store, native: native, clock: clock, ownerID: "owner", computerID: "computer", peer: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}}), publication, a.Clone())
	if _, err := root.rootState().Withdraw(); err != nil {
		t.Fatal(err)
	}
	return root, store, native, wire.ComputerSettingsListRequest{Publication: publication, WorkspaceId: "work", RelativePath: "."}
}
