package browse

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/tests/support/files"
)

// settingsProbe is one root that records what a listing asks of it.
type settingsProbe struct {
	*fixture
	calls []string
	renew error
	lease error
}

func (p *settingsProbe) settings() *Service {
	list := p.native.list
	p.native.list = func(ctx context.Context, r clientport.ListParams) (*clientport.ListResult, error) {
		p.calls = append(p.calls, "list")
		return list(ctx, r)
	}
	folders := browsecap.New(browsecap.Deps{
		Native: nativeFoldersStub(func() clientport.Folders {
			if p.native.calls < 0 {
				return nil
			}
			return p.native
		}),
		Clock: timeStub(func() clock.Clock { return p.clock })})
	return New(Deps{Folders: folders,
		Renew: refreshStub(func(context.Context) error { p.calls = append(p.calls, "renew"); return p.renew }),
		Lease: leaseStub(func(_ context.Context, publication identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
			p.calls = append(p.calls, "lease "+publication.PublishOperationID)
			return p.current, p.lease
		})})
}

func TestSettingsReadUnderTheRenewedPublication(t *testing.T) {
	cause := errors.New("cause")
	held := ListFolderCommand{
		Publication:  identity.Publication{PublishOperationID: "publish"},
		WorkspaceID:  "work",
		RelativePath: ".",
	}
	for name, test := range map[string]struct {
		change func(*settingsProbe, *ListFolderCommand)
		calls  []string
		// unread is the code of a failed reading, and err any other failure.
		unread string
		err    error
	}{
		"complete":          {func(*settingsProbe, *ListFolderCommand) {}, []string{"renew", "lease publish", "list"}, "", nil},
		"without workspace": {func(p *settingsProbe, _ *ListFolderCommand) { p.native.calls = -1 }, nil, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", nil},
		"renewal":           {func(p *settingsProbe, _ *ListFolderCommand) { p.renew = cause }, []string{"renew"}, "", cause},
		"lease":             {func(p *settingsProbe, _ *ListFolderCommand) { p.lease = cause }, []string{"renew", "lease publish"}, "", cause},
		"unapproved folder": {func(_ *settingsProbe, cmd *ListFolderCommand) { cmd.WorkspaceID = "other" }, []string{"renew", "lease publish"}, "AUTHORITY_PATH_DENIED", nil},
		"disk": {func(p *settingsProbe, _ *ListFolderCommand) {
			p.native.list = func(context.Context, clientport.ListParams) (*clientport.ListResult, error) {
				return nil, authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace")
			}
		}, []string{"renew", "lease publish", "list"}, "WORKSPACE_NOT_FOUND", nil},
	} {
		p, cmd := &settingsProbe{fixture: newFixture()}, held
		test.change(p, &cmd)
		out, err := p.settings().ListFolder(context.Background(), cmd)
		if !slices.Equal(p.calls, test.calls) {
			t.Error(name, "asked", p.calls)
		}
		var unread *Unread
		switch {
		case test.unread != "":
			if !errors.As(err, &unread) {
				t.Error(name, out, err)
				continue
			}
			assertFailure(t, out, unread.Cause, test.unread)
		case test.err != nil:
			if out != nil || err != test.err {
				t.Error(name, out, err)
			}
		default:
			if err != nil || !slices.Equal(out.Entries, []string{"file.txt", "folder/"}) || out.WorkspaceID != "work" {
				t.Error(name, out, err)
			}
		}
	}
}

// A failed reading is none of the root's, whatever its cause is.
func TestUnreadDoesNotUnwrap(t *testing.T) {
	cause := errors.New("cause")
	if err := error(&Unread{Cause: cause}); errors.Is(err, cause) || err.Error() != "the folder was not read: cause" {
		t.Fatal(err)
	}
}

// These are pure port fixtures, not native filesystem or publication evidence.
type testClock struct {
	now time.Time
}

func (c *testClock) Now() time.Time { return c.now }

type currentFunc func(context.Context, func(*authority.Approval) error) error

func (f currentFunc) WithCurrent(ctx context.Context, cb func(*authority.Approval) error) error {
	return f(ctx, cb)
}

type nativeFixture struct {
	files.Unasked
	calls int
	list  func(context.Context, clientport.ListParams) (*clientport.ListResult, error)
}

func (n *nativeFixture) List(ctx context.Context, r clientport.ListParams) (*clientport.ListResult, error) {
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
	approval := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 7,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/work",
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: "12",
				Inode:  "34",
			},
		}},
		Capabilities: []authority.Capability{authority.List},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    now.Add(time.Hour),
	}
	return &fixture{clock: &testClock{now: now},
		native: &nativeFixture{list: func(_ context.Context, r clientport.ListParams) (*clientport.ListResult, error) {
			return &clientport.ListResult{
				Binding: &clientport.DirectoryBinding{
					RelativePath: r.RelativePath,
					Root:         r.Workspace.Root,
					ApprovedRoot: r.Workspace.ApprovedRoot,
				},
				Entries: []string{"file.txt", "folder/"},
			}, nil
		}},
		current: func(_ context.Context, cb func(*authority.Approval) error) error {
			snapshot := approval.Clone()
			return cb(&snapshot)
		}}
}

func assertFailure(t *testing.T, result *ListFolderResult, err error, code string) {
	t.Helper()
	var failure *domain.AuthorityFailure
	if result != nil || !errors.As(err, &failure) || failure == nil || failure.Code != code {
		t.Fatalf("result=%+v error=%v, want %s", result, err, code)
	}
}

type refreshStub func(ctx context.Context) error

func (f refreshStub) Refresh(ctx context.Context) error {
	return f(ctx)
}

type leaseStub func(ctx context.Context, v identity.Publication) (capabilityport.CurrentOwnerApproval, error)

func (f leaseStub) Lease(ctx context.Context, v identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
	return f(ctx, v)
}

type nativeFoldersStub func() clientport.Folders

func (f nativeFoldersStub) NativeFolders() clientport.Folders {
	return f()
}

type foldersStub func() clientport.Folders

func (f foldersStub) NativeFolders() clientport.Folders {
	return f()
}

type timeStub func() clock.Clock

func (f timeStub) CurrentClock() clock.Clock {
	return f()
}
