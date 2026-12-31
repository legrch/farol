package browse

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/tests/support/files"
)

// These are pure port fixtures, not native filesystem or publication evidence.
type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

type currentFunc func(context.Context, func(*authority.Approval) error) error

func (f currentFunc) WithCurrent(ctx context.Context, cb func(*authority.Approval) error) error {
	return f(ctx, cb)
}

type nativeFixture struct {
	files.Unasked
	calls int
	list  func(context.Context, client.ListRequest) (*client.ListResponse, error)
}

func (n *nativeFixture) List(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
	n.calls++
	return n.list(ctx, r)
}

type fixture struct {
	clock   *testClock
	native  *nativeFixture
	current currentFunc
}

func newFixture() *fixture {
	now := time.UnixMilli(1800000000000)
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 7,
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.ReadAccess,
			RootIdentity: authority.RootIdentity{Device: "12", Inode: "34"}}},
		Capabilities: []authority.Capability{authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands,
		ExpiresAt: now.Add(time.Hour)}
	return &fixture{clock: &testClock{now: now},
		native: &nativeFixture{list: func(_ context.Context, r client.ListRequest) (*client.ListResponse, error) {
			return &client.ListResponse{Binding: &client.DirectoryBinding{RelativePath: r.RelativePath, Root: r.Workspace.Root, ApprovedRoot: r.Workspace.ApprovedRoot}, Entries: []string{"file.txt", "folder/"}}, nil
		}},
		current: func(_ context.Context, cb func(*authority.Approval) error) error {
			snapshot := approval.Clone()
			return cb(&snapshot)
		}}
}

func assertFailure(t *testing.T, result *ListResult, err error, code string) {
	t.Helper()
	var failure *domain.AuthorityFailure
	if result != nil || !errors.As(err, &failure) || failure == nil || failure.Code != code {
		t.Fatalf("result=%+v error=%v, want %s", result, err, code)
	}
}
