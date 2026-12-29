package browse

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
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
	list  func(context.Context, store.ListRequest) (*store.ListResponse, error)
}

func (n *nativeFixture) Read(context.Context, store.ReadRequest) (*store.ReadResponse, error) {
	panic("owner list must never read")
}

func (n *nativeFixture) List(ctx context.Context, r store.ListRequest) (*store.ListResponse, error) {
	n.calls++
	return n.list(ctx, r)
}

type fixture struct {
	approval     authority.Approval
	clock        *testClock
	native       *nativeFixture
	service      *Service
	currentCalls int
	afterCurrent func(int, *authority.Approval, error) error
}

func newFixture() *fixture {
	now := time.UnixMilli(1800000000000)
	f := &fixture{clock: &testClock{now: now}, approval: authority.Approval{
		OwnerID: "owner", ComputerID: "computer", Generation: 7,
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.ReadAccess,
			RootIdentity: authority.RootIdentity{Device: "12", Inode: "34"},
			GitMetadata:  &authority.GitMetadata{GitDirectory: "/work/.git", CommonDirectory: "/work/.git"}}},
		Capabilities: []authority.Capability{authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands,
		ExpiresAt: now.Add(time.Hour),
	}}
	f.native = &nativeFixture{list: func(_ context.Context, r store.ListRequest) (*store.ListResponse, error) {
		return &store.ListResponse{Binding: &store.DirectoryBinding{RelativePath: r.RelativePath, Root: r.Workspace.Root, ApprovedRoot: r.Workspace.ApprovedRoot}, Entries: []string{"file.txt", "folder/"}}, nil
	}}
	f.service = New(currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error {
		f.currentCalls++
		snapshot := f.approval.Clone()
		err := cb(&snapshot)
		if f.afterCurrent != nil {
			return f.afterCurrent(f.currentCalls, &snapshot, err)
		}
		return err
	}), f.native, f.clock)
	return f
}

func request() ListQuery { return ListQuery{WorkspaceID: "work", RelativePath: "."} }

func assertFailure(t *testing.T, result *ListResult, err error, code string) {
	t.Helper()
	var failure *authority.Failure
	if result != nil || !errors.As(err, &failure) || failure == nil || failure.Code != code {
		t.Fatalf("result=%+v error=%v, want %s", result, err, code)
	}
}

func TestMissingDependencies(t *testing.T) {
	for _, replace := range []func(*fixture){func(f *fixture) { f.service.native = nil }, func(f *fixture) { f.service.clock = nil }, func(f *fixture) { f.service.current = nil }} {
		f := newFixture()
		replace(f)
		out, err := f.service.List(context.Background(), request())
		assertFailure(t, out, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	}
}
