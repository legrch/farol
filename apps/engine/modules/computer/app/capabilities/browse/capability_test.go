package browse

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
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

func (n *nativeFixture) Read(context.Context, client.ReadRequest) (*client.ReadResponse, error) {
	panic("owner list must never read")
}

func (n *nativeFixture) List(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
	n.calls++
	return n.list(ctx, r)
}

type fixture struct {
	approval     authority.Approval
	clock        *testClock
	native       *nativeFixture
	service      *reading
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
	f.native = &nativeFixture{list: func(_ context.Context, r client.ListRequest) (*client.ListResponse, error) {
		return &client.ListResponse{Binding: &client.DirectoryBinding{RelativePath: r.RelativePath, Root: r.Workspace.Root, ApprovedRoot: r.Workspace.ApprovedRoot}, Entries: []string{"file.txt", "folder/"}}, nil
	}}
	f.service = &reading{current: currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error {
		f.currentCalls++
		snapshot := f.approval.Clone()
		err := cb(&snapshot)
		if f.afterCurrent != nil {
			return f.afterCurrent(f.currentCalls, &snapshot, err)
		}
		return err
	}), native: f.native, clock: f.clock}
	return f
}

func request() directoryQuery { return directoryQuery{WorkspaceID: "work", RelativePath: "."} }

func assertFailure(t *testing.T, result *capability.DirectoryRead, err error, code string) {
	t.Helper()
	var failure *domain.AuthorityFailure
	if result != nil || !errors.As(err, &failure) || failure == nil || failure.Code != code {
		t.Fatalf("result=%+v error=%v, want %s", result, err, code)
	}
}

func TestMissingDependencies(t *testing.T) {
	for _, replace := range []func(*fixture){func(f *fixture) { f.service.native = nil }, func(f *fixture) { f.service.clock = nil }, func(f *fixture) { f.service.current = nil }} {
		f := newFixture()
		replace(f)
		out, err := f.service.directory(context.Background(), request(), false)
		assertFailure(t, out, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	}
}

func TestCallbackProtocol(t *testing.T) {
	for _, phase := range []int{1, 2} {
		for _, kind := range []string{"skipped", "repeated", "mutated", "mutated expiry", "error after success", "swallowed error"} {
			t.Run(kind+string(rune('0'+phase)), func(t *testing.T) {
				f := newFixture()
				calls := 0
				f.service.current = currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error {
					calls++
					a := f.approval.Clone()
					if calls != phase {
						return cb(&a)
					}
					switch kind {
					case "skipped":
						return nil
					case "repeated":
						_ = cb(&a)
						_ = cb(&a)
						return nil
					case "mutated":
						err := cb(&a)
						a.Workspaces[0].GitMetadata.CommonDirectory = "/mutated"
						return err
					case "mutated expiry":
						err := cb(&a)
						a.ExpiresAt = a.ExpiresAt.Add(time.Hour)
						return err
					case "error after success":
						_ = cb(&a)
						return errors.New("private diagnostics")
					default:
						_ = cb(nil)
						return nil
					}
				})
				out, err := f.service.directory(context.Background(), request(), false)
				code := "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
				if kind == "swallowed error" {
					code = "COMPUTER_APPROVAL_NOT_FOUND"
				}
				assertFailure(t, out, err, code)
				if phase == 1 && f.native.calls != 0 {
					t.Fatal("native dispatch after broken callback")
				}
			})
		}
	}
}

func TestCurrentPortRefusalBeforeCallback(t *testing.T) {
	for _, phase := range []int{1, 2} {
		f := newFixture()
		calls := 0
		f.service.current = currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error {
			calls++
			if calls == phase {
				return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
			}
			a := f.approval.Clone()
			return cb(&a)
		})
		out, err := f.service.directory(context.Background(), request(), false)
		assertFailure(t, out, err, "AUTHORITY_COMPUTER_MISMATCH")
		if phase == 1 && f.native.calls != 0 {
			t.Fatal("dispatched after current refusal")
		}
	}
}

func TestCallbackErrorCannotBeSwallowed(t *testing.T) {
	f := newFixture()
	f.approval.Capabilities = nil
	f.afterCurrent = func(_ int, _ *authority.Approval, _ error) error { return nil }
	out, err := f.service.directory(context.Background(), request(), false)
	assertFailure(t, out, err, "AUTHORITY_CAPABILITY_DENIED")
	if f.native.calls != 0 {
		t.Fatal("swallowed policy error dispatched")
	}
}

func TestLateCallbackCannotExecute(t *testing.T) {
	f := newFixture()
	var late func(*authority.Approval) error
	f.service.current = currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error { late = cb; return nil })
	out, err := f.service.directory(context.Background(), request(), false)
	assertFailure(t, out, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if err := late(&f.approval); err == nil {
		t.Fatal("late callback admitted")
	}
	if f.native.calls != 0 {
		t.Fatal("late dispatch")
	}
}

func TestBoundListAndIndependentCopies(t *testing.T) {
	f := newFixture()
	f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/secret"}}
	var output *client.ListResponse
	var sent client.ListRequest
	f.native.list = func(_ context.Context, r client.ListRequest) (*client.ListResponse, error) {
		sent = r
		output = &client.ListResponse{Binding: &client.DirectoryBinding{RelativePath: r.RelativePath, Root: r.Workspace.Root, ApprovedRoot: r.Workspace.ApprovedRoot}, Entries: []string{"file.txt"}, Truncated: true}
		r.Workspace.DeniedPaths[0] = "modified-native-request"
		return output, nil
	}
	f.afterCurrent = func(call int, _ *authority.Approval, err error) error {
		if call == 2 {
			output.Entries[0] = "later-output"
			output.Binding.ApprovedRoot.Path = "/later"
		}
		return err
	}
	in := request()
	out, err := f.service.directory(context.Background(), in, false)
	if err != nil || out == nil {
		t.Fatalf("%+v %v", out, err)
	}
	if out.Root != "/work" || out.RootIdentity != (authority.RootIdentity{Device: "12", Inode: "34"}) || !reflect.DeepEqual(out.Entries, []string{"file.txt"}) || !out.Truncated || out.WorkspaceID != in.WorkspaceID || out.RelativePath != in.RelativePath {
		t.Fatalf("%+v", out)
	}
	if f.native.calls != 1 || f.currentCalls != 2 || sent.Workspace.ExactFilePaths != nil || f.approval.ExcludedPaths[0].Path != "/work/secret" {
		t.Fatal("wrong dispatch or shared authority")
	}
	out.Entries[0] = "caller-change"
	if output.Entries[0] != "later-output" {
		t.Fatal("shared output")
	}
}

func TestAdmissionRefusals(t *testing.T) {
	cases := []struct {
		name, code string
		change     func(*fixture)
		req        directoryQuery
	}{
		{"missing list", "AUTHORITY_CAPABILITY_DENIED", func(f *fixture) { f.approval.Capabilities = []authority.Capability{authority.Read} }, request()},
		{"empty capabilities", "AUTHORITY_CAPABILITY_DENIED", func(f *fixture) { f.approval.Capabilities = nil }, request()},
		{"expired", "AUTHORITY_EXPIRED", func(f *fixture) { f.approval.ExpiresAt = f.clock.now.Add(-time.Millisecond) }, request()},
		{"expiry exact", "AUTHORITY_EXPIRED", func(f *fixture) { f.approval.ExpiresAt = f.clock.now }, request()},
		{"excluded alias", "AUTHORITY_PATH_DENIED", func(f *fixture) {
			f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/Café"}}
		}, directoryQuery{WorkspaceID: "work", RelativePath: "CAFE\u0301/child"}},
		{"excluded loose alias", "AUTHORITY_PATH_DENIED", func(f *fixture) {
			f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/Café"}}
		}, directoryQuery{WorkspaceID: "work", RelativePath: "CAFE"}},
		{"traversal", "COMPUTER_INVALID_REQUEST", nil, directoryQuery{WorkspaceID: "work", RelativePath: "../private"}},
		{"absolute", "COMPUTER_INVALID_REQUEST", nil, directoryQuery{WorkspaceID: "work", RelativePath: "/work"}},
		{"empty path", "COMPUTER_INVALID_REQUEST", nil, directoryQuery{WorkspaceID: "work"}},
		{"long component", "COMPUTER_INVALID_REQUEST", nil, directoryQuery{WorkspaceID: "work", RelativePath: strings.Repeat("x", 256)}},
		{"root binding absent", "COMPUTER_APPROVAL_INVALID", func(f *fixture) { f.approval.Workspaces[0].RootIdentity.Inode = "" }, request()},
		{"duplicate workspace", "COMPUTER_APPROVAL_INVALID", func(f *fixture) { f.approval.Workspaces = append(f.approval.Workspaces, f.approval.Workspaces[0]) }, request()},
		{"unknown workspace", "AUTHORITY_PATH_DENIED", nil, directoryQuery{WorkspaceID: "other", RelativePath: "."}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			if tc.change != nil {
				tc.change(f)
			}
			out, err := f.service.directory(context.Background(), tc.req, false)
			assertFailure(t, out, err, tc.code)
			if f.native.calls != 0 {
				t.Fatal("native dispatch after refusal")
			}
		})
	}
}

func TestFinalWithdrawalAndPolicyChanges(t *testing.T) {
	changes := []struct {
		name   string
		change func(*fixture)
	}{
		{"owner", func(f *fixture) { f.approval.OwnerID = "other" }},
		{"computer", func(f *fixture) { f.approval.ComputerID = "other" }},
		{"generation", func(f *fixture) { f.approval.Generation++ }},
		{"root", func(f *fixture) { f.approval.Workspaces[0].Root = "/other" }},
		{"inode", func(f *fixture) { f.approval.Workspaces[0].RootIdentity.Inode = "35" }},
		{"git metadata", func(f *fixture) { f.approval.Workspaces[0].GitMetadata.CommonDirectory = "/other" }},
		{"access", func(f *fixture) { f.approval.Workspaces[0].Access = authority.WriteAccess }},
		{"capability", func(f *fixture) { f.approval.Capabilities = nil }},
		{"exclusion", func(f *fixture) {
			f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/file.txt"}}
		}},
		{"network", func(f *fixture) { f.approval.Network = authority.ApprovedNetwork }},
		{"commands", func(f *fixture) { f.approval.Commands = authority.WorkspaceCommands }},
	}
	for _, tc := range changes {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			list := f.native.list
			f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
				out, err := list(ctx, r)
				tc.change(f)
				return out, err
			}
			out, err := f.service.directory(context.Background(), request(), false)
			assertFailure(t, out, err, "AUTHORITY_COMPUTER_MISMATCH")
		})
	}
	for _, phase := range []int{1, 2} {
		t.Run("nil approval phase "+string(rune('0'+phase)), func(t *testing.T) {
			f := newFixture()
			calls := 0
			f.service.current = currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error {
				calls++
				if calls == phase {
					return cb(nil)
				}
				a := f.approval.Clone()
				return cb(&a)
			})
			out, err := f.service.directory(context.Background(), request(), false)
			assertFailure(t, out, err, "COMPUTER_APPROVAL_NOT_FOUND")
			if phase == 1 && f.native.calls != 0 {
				t.Fatal("dispatched")
			}
		})
	}
}

func TestFixedLifetimeAndExpiry(t *testing.T) {
	cases := []struct {
		name                         string
		elapsed, expiry, finalExpiry time.Duration
		ok                           bool
	}{
		{"before deadline", 15*time.Second - time.Nanosecond, time.Hour, time.Hour, true},
		{"deadline exact", 15 * time.Second, time.Hour, time.Hour, false},
		{"after deadline", 16 * time.Second, time.Hour, time.Hour, false},
		{"original expiry exact despite renewal", 5 * time.Second, 5 * time.Second, time.Hour, false},
		{"shortened expiry exact", 5 * time.Second, time.Hour, 5 * time.Second, false},
		{"renewal within original lease", 4 * time.Second, 5 * time.Second, time.Hour, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			start := f.clock.now
			f.approval.ExpiresAt = start.Add(tc.expiry)
			list := f.native.list
			f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
				out, err := list(ctx, r)
				f.clock.now = start.Add(tc.elapsed)
				f.approval.ExpiresAt = start.Add(tc.finalExpiry)
				return out, err
			}
			out, err := f.service.directory(context.Background(), request(), false)
			if tc.ok {
				if err != nil || out == nil {
					t.Fatalf("%+v %v", out, err)
				}
			} else {
				assertFailure(t, out, err, "AUTHORITY_EXPIRED")
			}
		})
	}
	t.Run("clock moves between callback and dispatch", func(t *testing.T) {
		f := newFixture()
		f.afterCurrent = func(_ int, _ *authority.Approval, err error) error {
			f.clock.now = f.clock.now.Add(15 * time.Second)
			return err
		}
		out, err := f.service.directory(context.Background(), request(), false)
		assertFailure(t, out, err, "AUTHORITY_EXPIRED")
		if f.native.calls != 0 {
			t.Fatal("late native dispatch")
		}
	})
	t.Run("clock moves after final callback", func(t *testing.T) {
		f := newFixture()
		f.afterCurrent = func(call int, _ *authority.Approval, err error) error {
			if call == 2 {
				f.clock.now = f.clock.now.Add(15 * time.Second)
			}
			return err
		}
		out, err := f.service.directory(context.Background(), request(), false)
		assertFailure(t, out, err, "AUTHORITY_EXPIRED")
	})
}

func TestMalformedNativeOutput(t *testing.T) {
	cases := []struct {
		name, code string
		change     func(*client.ListResponse)
	}{
		{"nil binding", "WORKSPACE_HELPER_FAILED", func(o *client.ListResponse) { o.Binding = nil }},
		{"crossed path", "WORKSPACE_ROOT_CHANGED", func(o *client.ListResponse) { o.Binding.RelativePath = "other" }},
		{"crossed root", "WORKSPACE_ROOT_CHANGED", func(o *client.ListResponse) { o.Binding.Root = "/other" }},
		{"crossed approved path", "WORKSPACE_ROOT_CHANGED", func(o *client.ListResponse) { o.Binding.ApprovedRoot.Path = "/other" }},
		{"crossed device", "WORKSPACE_ROOT_CHANGED", func(o *client.ListResponse) { o.Binding.ApprovedRoot.Device = "13" }},
		{"crossed inode", "WORKSPACE_ROOT_CHANGED", func(o *client.ListResponse) { o.Binding.ApprovedRoot.Inode = "35" }},
		{"too many entries", "WORKSPACE_HELPER_FAILED", func(o *client.ListResponse) { o.Entries = make([]string, 501) }},
		{"traversal entry", "WORKSPACE_HELPER_FAILED", func(o *client.ListResponse) { o.Entries = []string{"../secret"} }},
		{"nested entry", "WORKSPACE_HELPER_FAILED", func(o *client.ListResponse) { o.Entries = []string{"nested/file"} }},
		{"empty entry", "WORKSPACE_HELPER_FAILED", func(o *client.ListResponse) { o.Entries = []string{""} }},
		{"duplicate entry", "WORKSPACE_HELPER_FAILED", func(o *client.ListResponse) { o.Entries = []string{"same", "same/"} }},
		{"double slash", "WORKSPACE_HELPER_FAILED", func(o *client.ListResponse) { o.Entries = []string{"folder//"} }},
		{"excluded entry alias", "AUTHORITY_PATH_DENIED", func(o *client.ListResponse) { o.Entries = []string{"SECRET/"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/secret"}}
			list := f.native.list
			f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
				out, err := list(ctx, r)
				tc.change(out)
				return out, err
			}
			out, err := f.service.directory(context.Background(), request(), false)
			assertFailure(t, out, err, tc.code)
		})
	}
	t.Run("nil output", func(t *testing.T) {
		f := newFixture()
		f.native.list = func(context.Context, client.ListRequest) (*client.ListResponse, error) { return nil, nil }
		out, err := f.service.directory(context.Background(), request(), false)
		assertFailure(t, out, err, "WORKSPACE_HELPER_FAILED")
	})
}

func TestNilAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []context.Context{nil, ctx} {
		f := newFixture()
		out, err := f.service.directory(c, request(), false)
		assertFailure(t, out, err, "WORKSPACE_REQUEST_CANCELLED")
		if f.native.calls != 0 {
			t.Fatal("cancelled dispatch")
		}
	}
	for _, s := range []*reading{nil, {nil, &nativeFixture{}, &testClock{}}, {currentFunc(nil), nil, &testClock{}}, {currentFunc(nil), &nativeFixture{}, nil}} {
		out, err := s.directory(context.Background(), request(), false)
		assertFailure(t, out, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	}
}

// The deadline context is a pure value fixture; it owns no timer or goroutine.
type deadlineContext struct {
	context.Context
	deadline time.Time
}

func (c deadlineContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestCallerDeadlineExact(t *testing.T) {
	for _, during := range []bool{false, true} {
		f := newFixture()
		d := f.clock.now.Add(3 * time.Second)
		ctx := deadlineContext{context.Background(), d}
		if during {
			list := f.native.list
			f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
				out, err := list(ctx, r)
				f.clock.now = d
				return out, err
			}
		} else {
			f.clock.now = d
		}
		out, err := f.service.directory(ctx, request(), false)
		assertFailure(t, out, err, "AUTHORITY_EXPIRED")
		if !during && f.native.calls != 0 {
			t.Fatal("deadline dispatch")
		}
	}
}

func TestNativeBoundedCases(t *testing.T) {
	for _, size := range []int{0, 500} {
		for _, truncated := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%v", size, truncated), func(t *testing.T) {
				f := newFixture()
				list := f.native.list
				f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
					out, err := list(ctx, r)
					out.Entries = make([]string, size)
					for i := range out.Entries {
						out.Entries[i] = fmt.Sprintf("entry-%d", i)
					}
					out.Truncated = truncated
					return out, err
				}
				out, err := f.service.directory(context.Background(), request(), false)
				if err != nil || out == nil || len(out.Entries) != size || out.Truncated != truncated {
					t.Fatalf("%+v %v", out, err)
				}
			})
		}
	}
}

func TestNativeErrorWithOutputRefuses(t *testing.T) {
	f := newFixture()
	list := f.native.list
	f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
		out, _ := list(ctx, r)
		return out, authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")
	}
	out, err := f.service.directory(context.Background(), request(), false)
	assertFailure(t, out, err, "WORKSPACE_PATH_REFUSED")
	if f.currentCalls != 1 || f.native.calls != 1 {
		t.Fatal("unexpected retry or disclosure")
	}
}

func TestCancellationDuringIOAndAfterFinalCallback(t *testing.T) {
	for _, afterFinal := range []bool{false, true} {
		f := newFixture()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if afterFinal {
			f.afterCurrent = func(call int, _ *authority.Approval, err error) error {
				if call == 2 {
					cancel()
				}
				return err
			}
		} else {
			list := f.native.list
			f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
				out, err := list(ctx, r)
				cancel()
				return out, err
			}
		}
		out, err := f.service.directory(ctx, request(), false)
		assertFailure(t, out, err, "WORKSPACE_REQUEST_CANCELLED")
	}
}

func TestSelectedDirectoryBindingAndExclusions(t *testing.T) {
	f := newFixture()
	f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/selected/secret"}}
	list := f.native.list
	f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
		if r.RelativePath != "selected" || r.Workspace.Root != "/work" || !reflect.DeepEqual(r.Workspace.DeniedPaths, []string{"selected/secret"}) {
			t.Fatalf("wrong descriptor: %+v", r)
		}
		return list(ctx, r)
	}
	out, err := f.service.directory(context.Background(), directoryQuery{WorkspaceID: "work", RelativePath: "selected"}, false)
	if err != nil || out == nil || out.RelativePath != "selected" || out.Root != "/work" {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestNilEntriesNormalizeToEmptyArray(t *testing.T) {
	f := newFixture()
	list := f.native.list
	f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
		out, err := list(ctx, r)
		out.Entries = nil
		return out, err
	}
	out, err := f.service.directory(context.Background(), request(), false)
	if err != nil || out == nil || out.Entries == nil || len(out.Entries) != 0 {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestEntryUTF8ByteBound(t *testing.T) {
	f := newFixture()
	list := f.native.list
	f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
		out, err := list(ctx, r)
		out.Entries = []string{strings.Repeat("é", 513)}
		return out, err
	}
	out, err := f.service.directory(context.Background(), request(), false)
	assertFailure(t, out, err, "WORKSPACE_HELPER_FAILED")
}

func TestFilePolicySettingsListAndVerificationSnapshotPropagation(t *testing.T) {
	for _, mode := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		f := newFixture()
		f.approval.FilePolicy = mode
		f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
		f.native.list = func(_ context.Context, r client.ListRequest) (*client.ListResponse, error) {
			if r.Workspace.FilePolicy != mode || !slices.Equal(r.Workspace.DeniedPaths, []string{"private"}) || r.Workspace.ExactFilePaths != nil {
				t.Fatalf("lost list policy: %+v", r.Workspace)
			}
			return &client.ListResponse{Binding: &client.DirectoryBinding{RelativePath: r.RelativePath, Root: r.Workspace.Root, ApprovedRoot: r.Workspace.ApprovedRoot}, Entries: []string{"file.txt"}}, nil
		}
		if _, err := f.service.directory(context.Background(), request(), false); err != nil {
			t.Fatal(err)
		}
		snap := newSnapshotFixture()
		snap.approval.FilePolicy = mode
		snap.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/selected/private"}}
		snap.reader.read = func(_ context.Context, r client.ReadRequest) (*client.ReadResponse, error) {
			if r.Workspace.FilePolicy != mode || !slices.Equal(r.Workspace.DeniedPaths, []string{"selected/private"}) || r.Range != nil {
				t.Fatalf("lost verification policy: %+v", r.Workspace)
			}
			return snapshotOutput("hello", false), nil
		}
		if _, err := snap.service.snapshot(context.Background(), snapshotRequest().WorkspaceID, snapshotRequest().RelativePath); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFilePolicySettingsTransitionRefusesDisclosure(t *testing.T) {
	f := newFixture()
	list := f.native.list
	f.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
		f.approval.FilePolicy = authority.RootScopedFiles
		return list(ctx, r)
	}
	out, err := f.service.directory(context.Background(), request(), false)
	assertFailure(t, out, err, "AUTHORITY_COMPUTER_MISMATCH")
	if f.native.calls != 1 {
		t.Fatal("list repeated")
	}
	snap := newSnapshotFixture()
	snap.reader.read = func(context.Context, client.ReadRequest) (*client.ReadResponse, error) {
		snap.approval.FilePolicy = authority.RootScopedFiles
		return snapshotOutput("hello", false), nil
	}
	read, err := snap.service.snapshot(context.Background(), snapshotRequest().WorkspaceID, snapshotRequest().RelativePath)
	snapshotFailure(t, read, err, "AUTHORITY_COMPUTER_MISMATCH")
	if snap.reader.calls != 1 {
		t.Fatal("verification repeated")
	}
}

func TestFilePolicySettingsUnknownRefusesBeforeIO(t *testing.T) {
	f := newFixture()
	f.approval.FilePolicy = "unknown"
	out, err := f.service.directory(context.Background(), request(), false)
	assertFailure(t, out, err, "COMPUTER_APPROVAL_INVALID")
	if f.native.calls != 0 {
		t.Fatal("unknown policy dispatched list")
	}
	snap := newSnapshotFixture()
	snap.approval.FilePolicy = "unknown"
	read, err := snap.service.snapshot(context.Background(), snapshotRequest().WorkspaceID, snapshotRequest().RelativePath)
	snapshotFailure(t, read, err, "COMPUTER_APPROVAL_INVALID")
	if snap.reader.calls != 0 {
		t.Fatal("unknown policy dispatched verification")
	}
}

// disk answers every read of the folder, or fails them all.
type disk struct {
	files.Unasked
	err      error
	bytes    uint64
	matches  int
	excluded string
}

func binding(r client.Descriptor, relativePath string) *client.DirectoryBinding {
	return &client.DirectoryBinding{RelativePath: relativePath, Root: r.Root, ApprovedRoot: r.ApprovedRoot, WritableByOthers: true}
}
func (d disk) Inspect(_ context.Context, r client.ListRequest) (*client.DirectoryBinding, error) {
	return binding(r.Workspace, r.RelativePath), d.err
}
func (d disk) GitMetadata(context.Context, workspace.Root, bool) (*authority.GitMetadata, error) {
	return nil, nil
}
func (d disk) List(_ context.Context, r client.ListRequest) (*client.ListResponse, error) {
	return &client.ListResponse{Binding: binding(r.Workspace, r.RelativePath), Entries: []string{"a"}}, d.err
}
func (d disk) Search(_ context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
	found := make([]workspace.Match, d.matches)
	for i := range found {
		found[i] = workspace.Match{Path: "a", Line: 1}
	}
	return &client.SearchResponse{Binding: binding(r.Workspace, r.RelativePath), Matches: found}, d.err
}
func (d disk) Read(context.Context, client.ReadRequest) (*client.ReadResponse, error) {
	return &client.ReadResponse{Text: strings.Repeat("a", int(d.bytes)), Bytes: d.bytes, SHA256: strings.Repeat("ab", 32)}, d.err
}

// published is a publication that answers every look, renewal and lease, or
// fails them all.
type published struct {
	err      error
	excluded string
}

func (p published) Acknowledged(context.Context, uint64) (identity.Publication, error) {
	return identity.Publication{}, p.err
}
func (p published) Refresh(context.Context) error { return p.err }
func (p published) Lease(context.Context, identity.Publication) (capability.CurrentOwnerApproval, error) {
	now := time.UnixMilli(1800000000000)
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 1,
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: folderA, Root: "/root", Access: authority.ReadAccess,
			RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.Read, authority.List, authority.Search}, Network: authority.NoNetwork, Commands: authority.NoCommands,
		ExpiresAt: now.Add(time.Hour)}
	if p.excluded != "" {
		approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: folderA, Path: p.excluded}}
	}
	return currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error {
		current := approval.Clone()
		return cb(&current)
	}), p.err
}

func composed(publication published, d disk) *Capability {
	publication.excluded = d.excluded
	return New(Deps{Publication: publication, Native: func() client.Folders { return d },
		Clock: func() clock.Clock { return &testClock{now: time.UnixMilli(1800000000000)} }})
}

func over(d disk) *Capability { return composed(published{}, d) }

// file is the scope with a file's path: a snapshot of the root is no request.
func file(scope capability.FolderScope) capability.FolderScope {
	if scope.RelativePath == "." {
		scope.RelativePath = "a"
	}
	return scope
}

const folderA = "00000000-0000-4000-8000-000000000001"

var scope = capability.FolderScope{Generation: 1, WorkspaceID: folderA, RelativePath: ".", Pattern: "x"}

// reads is every read's error.
func reads(b *Capability, scope capability.FolderScope) []error {
	ctx := context.Background()
	_, inspect := b.Inspect(ctx, scope)
	_, list := b.List(ctx, scope)
	_, search := b.Search(ctx, scope)
	_, snapshot := b.Snapshot(ctx, file(scope))
	return []error{inspect, list, search, snapshot}
}

func failures(t *testing.T, b *Capability, scope capability.FolderScope, code string, unknown bool) {
	t.Helper()
	for i, err := range reads(b, scope) {
		var failure *domain.FolderFailure
		if !errors.As(err, &failure) || failure.Code != code || failure.Unknown != unknown {
			t.Error(i, err)
		}
	}
}

func TestAReadPassesWhatTheContractAnswers(t *testing.T) {
	ctx := context.Background()
	b := over(disk{bytes: 4, matches: 1})
	for _, err := range reads(b, scope) {
		if err != nil {
			t.Fatal(err)
		}
	}
	found, _ := b.Inspect(ctx, scope)
	if found.Root != (workspace.Root{Path: "/root", Device: "1", Inode: "2"}) || !found.WritableByOthers || found.Git != nil {
		t.Fatalf("%+v", found)
	}
}

func TestARefusalKeepsItsCodeAndTheRestIsUnknown(t *testing.T) {
	failures(t, over(disk{err: authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")}), scope, "WORKSPACE_PATH_REFUSED", false)
	// A reading of this disk always answers what it was asked, so the check of
	// every method is asked directly.
	if asked(scope, "other", scope.RelativePath) || asked(scope, scope.WorkspaceID, "other") || !asked(scope, scope.WorkspaceID, scope.RelativePath) ||
		crossed.Code != folder.CodeReadFailed || !crossed.Unknown {
		t.Fatal("a crossed reply would pass")
	}
	failures(t, composed(published{err: errors.New("lost")}, disk{}), scope, folder.CodeReadFailed, true)
	failures(t, composed(published{err: &domain.FolderFailure{Code: "AUTHORITY_EXPIRED"}}, disk{}), scope, "AUTHORITY_EXPIRED", false)
	failures(t, New(Deps{}), scope, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", false)
}

func TestTheBoundsOfTheWireStay(t *testing.T) {
	ctx := context.Background()
	b := over(disk{bytes: snapshotBytes + 1, matches: searchMatches + 1})
	if _, err := b.Snapshot(ctx, file(scope)); err == nil {
		t.Fatal("a large snapshot passed")
	}
	if _, err := b.Search(ctx, scope); err == nil {
		t.Fatal("too many matches passed")
	}
}

// Only an allowlisted code and source leave a read; an exclusion is told.
func TestAReadDisclosesOnlyAllowlistedFailures(t *testing.T) {
	failures(t, over(disk{err: authority.Fail("SYNTHETIC_PRIVATE", "native-workspace")}), scope, "WORKSPACE_HELPER_FAILED", false)
	failures(t, over(disk{err: authority.Fail("WORKSPACE_NOT_FOUND", "synthetic")}), scope, "WORKSPACE_HELPER_FAILED", false)
	inside := scope
	inside.RelativePath = "a"
	failures(t, over(disk{excluded: "/root/a"}), inside, folder.CodePathExcluded, false)
}

func (f *fixture) parts() client.Folders { return f.native }
func (f *fixture) ticking() clock.Clock  { return f.clock }
