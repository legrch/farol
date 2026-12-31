package browse

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Pure owner/current/native doubles only. No filesystem or interpreter is used.
type ownerSearchNative struct {
	*nativeFixture
	calls  int
	search func(context.Context, client.SearchRequest) (*client.SearchResponse, error)
}

func (n *ownerSearchNative) Search(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
	n.calls++
	return n.search(ctx, r)
}
func ownerSearchFixture() (*fixture, *ownerSearchNative) {
	f := newFixture()
	f.approval.Capabilities = []authority.Capability{authority.Search}
	n := &ownerSearchNative{nativeFixture: f.native, search: ownerSearchOutput}
	f.service.native = n
	return f, n
}
func ownerSearchOutput(_ context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
	path := "nested/note.md"
	if r.RelativePath != "." {
		path = r.RelativePath
	}
	return &client.SearchResponse{Binding: &client.DirectoryBinding{Root: r.Workspace.Root, RelativePath: r.RelativePath, ApprovedRoot: r.Workspace.ApprovedRoot}, Matches: []workspace.Match{{Path: path, Line: 2, Text: "known 🌊\ttext", Truncated: true}}, ResultLimited: true}, nil
}

// ownerSearch is what one search is asked with.
type ownerSearch struct{ WorkspaceID, RelativePath, Pattern string }

func ownerSearchRequest() ownerSearch {
	return ownerSearch{WorkspaceID: "work", RelativePath: ".", Pattern: "known"}
}
func ownerSearchFailure(t *testing.T, out *hits, err error, code string) {
	t.Helper()
	var f *domain.AuthorityFailure
	if out != nil || !errors.As(err, &f) || f.Code != code {
		t.Fatalf("out=%+v err=%v, want %s", out, err, code)
	}
}

func TestOwnerSearchBindingAndIndependentValues(t *testing.T) {
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		t.Run(string(policy), func(t *testing.T) {
			f, n := ownerSearchFixture()
			f.approval.FilePolicy = policy
			f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
			ctx := context.WithValue(context.Background(), struct{}{}, "original")
			var raw *client.SearchResponse
			n.search = func(got context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
				if got != ctx || r.Pattern != "known" || r.RelativePath != "." || r.Workspace.FilePolicy != policy || r.Workspace.WorkspaceID != "work" || r.Workspace.Root != "/work" || r.Workspace.ApprovedRoot != (workspace.Root{Path: "/work", Device: "12", Inode: "34"}) || !reflect.DeepEqual(r.Workspace.DeniedPaths, []string{"private"}) || r.Workspace.ExactFilePaths != nil {
					t.Fatalf("lost binding: %+v", r)
				}
				r.Workspace.DeniedPaths[0] = "modified-request"
				raw, _ = ownerSearchOutput(got, r)
				return raw, nil
			}
			f.afterCurrent = func(call int, _ *authority.Approval, err error) error {
				if call == 2 {
					raw.Matches[0].Text = "later"
					raw.Matches[0].Path = "../escape"
					raw.Binding.ApprovedRoot.Inode = "99"
					raw.ResultLimited, raw.ScanLimited = false, true
				}
				return err
			}
			out, err := f.service.search(ctx, "work", ".", "known")
			if err != nil || out == nil || out.workspaceID != "work" || out.relativePath != "." || out.pattern != "known" || out.root != (workspace.Root{Path: "/work", Device: "12", Inode: "34"}) || len(out.matches) != 1 || out.matches[0] != (workspace.Match{Path: "nested/note.md", Line: 2, Text: "known 🌊\ttext", Truncated: true}) || !out.resultLimited || out.scanLimited {
				t.Fatalf("%+v %v", out, err)
			}
			if n.calls != 1 || f.native.calls != 0 || f.currentCalls != 2 || f.approval.ExcludedPaths[0].Path != "/work/private" {
				t.Fatal("wrong dispatch or shared approval")
			}
			out.matches[0].Text = "caller"
			if raw.Matches[0].Text != "later" {
				t.Fatal("output aliases native")
			}
		})
	}
}

func TestOwnerSearchAdmissionRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		change     func(*fixture, *ownerSearch)
	}{
		{"read only", "AUTHORITY_CAPABILITY_DENIED", func(f *fixture, _ *ownerSearch) { f.approval.Capabilities = []authority.Capability{authority.Read} }},
		{"list only", "AUTHORITY_CAPABILITY_DENIED", func(f *fixture, _ *ownerSearch) { f.approval.Capabilities = []authority.Capability{authority.List} }},
		{"expired", "AUTHORITY_EXPIRED", func(f *fixture, _ *ownerSearch) { f.approval.ExpiresAt = f.clock.now }},
		{"excluded scope", "AUTHORITY_PATH_DENIED", func(f *fixture, r *ownerSearch) {
			f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/Café"}}
			r.RelativePath = "CAFE/child"
		}},
		{"unknown workspace", "AUTHORITY_PATH_DENIED", func(_ *fixture, r *ownerSearch) { r.WorkspaceID = "other" }},
		{"invalid workspace", "COMPUTER_INVALID_REQUEST", func(_ *fixture, r *ownerSearch) { r.WorkspaceID = "" }},
		{"traversal", "COMPUTER_INVALID_REQUEST", func(_ *fixture, r *ownerSearch) { r.RelativePath = "../escape" }},
		{"empty pattern", "WORKSPACE_INVALID_REQUEST", func(_ *fixture, r *ownerSearch) { r.Pattern = "" }},
		{"invalid UTF8", "WORKSPACE_INVALID_REQUEST", func(_ *fixture, r *ownerSearch) { r.Pattern = "\xff" }},
		{"pattern byte limit", "WORKSPACE_INVALID_REQUEST", func(_ *fixture, r *ownerSearch) { r.Pattern = strings.Repeat("🌊", 1025) }},
		{"control pattern", "WORKSPACE_INVALID_REQUEST", func(_ *fixture, r *ownerSearch) { r.Pattern = "bad\npattern" }},
		{"DEL pattern", "WORKSPACE_INVALID_REQUEST", func(_ *fixture, r *ownerSearch) { r.Pattern = "bad\x7fpattern" }},
		{"invalid root identity", "COMPUTER_APPROVAL_INVALID", func(f *fixture, _ *ownerSearch) { f.approval.Workspaces[0].RootIdentity.Inode = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, n := ownerSearchFixture()
			r := ownerSearchRequest()
			tc.change(f, &r)
			out, err := f.service.search(context.Background(), r.WorkspaceID, r.RelativePath, r.Pattern)
			ownerSearchFailure(t, out, err, tc.code)
			if n.calls != 0 || f.native.calls != 0 {
				t.Fatal("refused operation reached native")
			}
		})
	}
}

func TestOwnerSearchFinalAuthorityChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*fixture)
	}{
		{"owner", func(f *fixture) { f.approval.OwnerID = "other" }},
		{"computer", func(f *fixture) { f.approval.ComputerID = "other" }},
		{"generation", func(f *fixture) { f.approval.Generation++ }},
		{"root", func(f *fixture) { f.approval.Workspaces[0].Root = "/other" }},
		{"root inode", func(f *fixture) { f.approval.Workspaces[0].RootIdentity.Inode = "35" }},
		{"root device", func(f *fixture) { f.approval.Workspaces[0].RootIdentity.Device = "13" }},
		{"file policy", func(f *fixture) { f.approval.FilePolicy = authority.RootScopedFiles }},
		{"capability", func(f *fixture) { f.approval.Capabilities = nil }},
		{"exclusions", func(f *fixture) {
			f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/nested"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, n := ownerSearchFixture()
			n.search = func(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
				out, err := ownerSearchOutput(ctx, r)
				tc.change(f)
				return out, err
			}
			out, err := f.service.search(context.Background(), "work", ".", "known")
			ownerSearchFailure(t, out, err, "AUTHORITY_COMPUTER_MISMATCH")
			if n.calls != 1 {
				t.Fatal("retried")
			}
		})
	}
	for _, phase := range []int{1, 2} {
		t.Run(fmt.Sprintf("withdrawal/%d", phase), func(t *testing.T) {
			f, n := ownerSearchFixture()
			calls := 0
			f.service.current = currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error {
				calls++
				if calls == phase {
					return cb(nil)
				}
				a := f.approval.Clone()
				return cb(&a)
			})
			out, err := f.service.search(context.Background(), "work", ".", "known")
			ownerSearchFailure(t, out, err, "COMPUTER_APPROVAL_NOT_FOUND")
			if n.calls != phase-1 {
				t.Fatal("wrong dispatch count")
			}
		})
	}
}

func TestOwnerSearchFixedDeadline(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		elapsed, expiry, finalExpiry time.Duration
		ok                           bool
	}{
		{"before deadline", 15*time.Second - time.Nanosecond, time.Hour, time.Hour, true},
		{"deadline exact", 15 * time.Second, time.Hour, time.Hour, false},
		{"original expiry despite renewal", 5 * time.Second, 5 * time.Second, time.Hour, false},
		{"shortened expiry", 5 * time.Second, time.Hour, 5 * time.Second, false},
		{"renewal within original lease", 4 * time.Second, 5 * time.Second, time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, n := ownerSearchFixture()
			start := f.clock.now
			f.approval.ExpiresAt = start.Add(tc.expiry)
			n.search = func(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
				out, err := ownerSearchOutput(ctx, r)
				f.clock.now = start.Add(tc.elapsed)
				f.approval.ExpiresAt = start.Add(tc.finalExpiry)
				return out, err
			}
			out, err := f.service.search(context.Background(), "work", ".", "known")
			if tc.ok {
				if out == nil || err != nil {
					t.Fatalf("%+v %v", out, err)
				}
			} else {
				ownerSearchFailure(t, out, err, "AUTHORITY_EXPIRED")
			}
		})
	}
	for _, phase := range []int{1, 2} {
		f, n := ownerSearchFixture()
		f.afterCurrent = func(call int, _ *authority.Approval, err error) error {
			if call == phase {
				f.clock.now = f.clock.now.Add(15 * time.Second)
			}
			return err
		}
		out, err := f.service.search(context.Background(), "work", ".", "known")
		ownerSearchFailure(t, out, err, "AUTHORITY_EXPIRED")
		if n.calls != phase-1 {
			t.Fatal("late dispatch or retry")
		}
	}
	f, n := ownerSearchFixture()
	deadline := f.clock.now.Add(time.Second)
	ctx := deadlineContext{context.Background(), deadline}
	n.search = func(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
		out, err := ownerSearchOutput(ctx, r)
		f.clock.now = deadline
		return out, err
	}
	out, err := f.service.search(ctx, "work", ".", "known")
	ownerSearchFailure(t, out, err, "AUTHORITY_EXPIRED")
}

func TestOwnerSearchMalformedOutputAndScope(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		change     func(*client.SearchResponse)
	}{
		{"nil binding", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Binding = nil }},
		{"crossed path", "WORKSPACE_ROOT_CHANGED", func(o *client.SearchResponse) { o.Binding.RelativePath = "other" }},
		{"crossed root", "WORKSPACE_ROOT_CHANGED", func(o *client.SearchResponse) { o.Binding.Root = "/other" }},
		{"crossed approved root", "WORKSPACE_ROOT_CHANGED", func(o *client.SearchResponse) { o.Binding.ApprovedRoot.Path = "/other" }},
		{"crossed inode", "WORKSPACE_ROOT_CHANGED", func(o *client.SearchResponse) { o.Binding.ApprovedRoot.Inode = "35" }},
		{"crossed device", "WORKSPACE_ROOT_CHANGED", func(o *client.SearchResponse) { o.Binding.ApprovedRoot.Device = "13" }},
		{"too many", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches = make([]workspace.Match, 101) }},
		{"zero line", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Line = 0 }},
		{"unsafe line", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Line = 9007199254740992 }},
		{"invalid text", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Text = "\xff" }},
		{"multiline text", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Text = "one\ntwo" }},
		{"control text", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Text = "one\x7ftwo" }},
		{"excerpt scalar bound", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Text = strings.Repeat("🌊", 501) }},
		{"root match", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Path = "." }},
		{"traversal", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Path = "../secret" }},
		{"absolute match", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Path = "/work/file" }},
		{"outside subtree", "WORKSPACE_HELPER_FAILED", func(o *client.SearchResponse) { o.Matches[0].Path = "nested-other/file" }},
		{"excluded alias", "AUTHORITY_PATH_DENIED", func(o *client.SearchResponse) { o.Matches[0].Path = "nested/PRIVATE/file" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, n := ownerSearchFixture()
			r := ownerSearchRequest()
			r.RelativePath = "nested"
			f.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/nested/private"}}
			n.search = func(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
				out, err := ownerSearchOutput(ctx, r)
				tc.change(out)
				return out, err
			}
			out, err := f.service.search(context.Background(), r.WorkspaceID, r.RelativePath, r.Pattern)
			ownerSearchFailure(t, out, err, tc.code)
		})
	}
	for _, code := range []string{"WORKSPACE_INVALID_REQUEST", "WORKSPACE_SEARCH_TIMEOUT", "WORKSPACE_PATH_REFUSED"} {
		f, n := ownerSearchFixture()
		n.search = func(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
			out, _ := ownerSearchOutput(ctx, r)
			return out, authority.Fail(code, "native-workspace")
		}
		out, err := f.service.search(context.Background(), "work", ".", "known")
		ownerSearchFailure(t, out, err, code)
		if n.calls != 1 {
			t.Fatal("native refusal retried")
		}
	}
	for _, nativeErr := range []error{nil, errors.New("private native diagnostic"), authority.Fail("PRIVATE", "private")} {
		f, n := ownerSearchFixture()
		n.search = func(context.Context, client.SearchRequest) (*client.SearchResponse, error) { return nil, nativeErr }
		out, err := f.service.search(context.Background(), "work", ".", "known")
		ownerSearchFailure(t, out, err, "WORKSPACE_HELPER_FAILED")
	}
}

func TestOwnerSearchPartialBounds(t *testing.T) {
	for _, size := range []int{0, 100} {
		for _, flags := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
			f, n := ownerSearchFixture()
			n.search = func(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
				out, err := ownerSearchOutput(ctx, r)
				out.Matches = nil
				for i := 0; i < size; i++ {
					out.Matches = append(out.Matches, workspace.Match{Path: "note.md", Line: 9007199254740991, Text: strings.Repeat("🌊", 500), Truncated: i%2 == 0})
				}
				out.ResultLimited, out.ScanLimited = flags[0], flags[1]
				return out, err
			}
			r := ownerSearchRequest()
			r.Pattern = strings.Repeat("🌊", 1024)
			out, err := f.service.search(context.Background(), r.WorkspaceID, r.RelativePath, r.Pattern)
			if err != nil || out == nil || out.matches == nil || len(out.matches) != size || out.resultLimited != flags[0] || out.scanLimited != flags[1] {
				t.Fatalf("%+v %v", out, err)
			}
		}
	}
}

func TestOwnerSearchSelectedFileAndSubtree(t *testing.T) {
	for _, tc := range []struct{ scope, path string }{
		{"nested/note.md", "nested/note.md"},
		{"nested", "nested/deeper/note.md"},
	} {
		f, n := ownerSearchFixture()
		r := ownerSearchRequest()
		r.RelativePath = tc.scope
		n.search = func(ctx context.Context, request client.SearchRequest) (*client.SearchResponse, error) {
			out, err := ownerSearchOutput(ctx, request)
			out.Matches[0].Path = tc.path
			return out, err
		}
		out, err := f.service.search(context.Background(), r.WorkspaceID, r.RelativePath, r.Pattern)
		if err != nil || out == nil || out.relativePath != tc.scope || out.matches[0].Path != tc.path || n.calls != 1 {
			t.Fatalf("%+v %v", out, err)
		}
	}
}

func TestOwnerSearchCallbackProtocol(t *testing.T) {
	for _, phase := range []int{1, 2} {
		for _, kind := range []string{"skipped", "repeated", "mutated", "error after callback", "swallowed"} {
			t.Run(fmt.Sprintf("%s/%d", kind, phase), func(t *testing.T) {
				f, n := ownerSearchFixture()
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
						a.Workspaces[0].RootIdentity.Inode = "99"
						return err
					case "error after callback":
						_ = cb(&a)
						return errors.New("private")
					default:
						_ = cb(nil)
						return nil
					}
				})
				out, err := f.service.search(context.Background(), "work", ".", "known")
				code := "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
				if kind == "swallowed" {
					code = "COMPUTER_APPROVAL_NOT_FOUND"
				}
				ownerSearchFailure(t, out, err, code)
				if n.calls != phase-1 {
					t.Fatal("bad callback dispatched or retried")
				}
			})
		}
	}
	f, n := ownerSearchFixture()
	var late func(*authority.Approval) error
	f.service.current = currentFunc(func(_ context.Context, cb func(*authority.Approval) error) error { late = cb; return nil })
	out, err := f.service.search(context.Background(), "work", ".", "known")
	ownerSearchFailure(t, out, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	a := f.approval.Clone()
	if late(&a) == nil || n.calls != 0 {
		t.Fatal("late callback admitted search")
	}
}

func TestOwnerSearchCancellationAndDependencies(t *testing.T) {
	for _, phase := range []int{0, 1, 2} {
		f, n := ownerSearchFixture()
		ctx, cancel := context.WithCancel(context.Background())
		if phase == 0 {
			cancel()
		} else if phase == 1 {
			n.search = func(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
				out, err := ownerSearchOutput(ctx, r)
				cancel()
				return out, err
			}
		} else {
			f.afterCurrent = func(call int, _ *authority.Approval, err error) error {
				if call == 2 {
					cancel()
				}
				return err
			}
		}
		out, err := f.service.search(ctx, "work", ".", "known")
		ownerSearchFailure(t, out, err, "WORKSPACE_REQUEST_CANCELLED")
		if phase == 0 && n.calls != 0 {
			t.Fatal("cancelled dispatch")
		}
		cancel()
	}
	f, n := ownerSearchFixture()
	out, err := f.service.search(nil, "work", ".", "known")
	ownerSearchFailure(t, out, err, "WORKSPACE_REQUEST_CANCELLED")
	if n.calls != 0 {
		t.Fatal("nil context dispatch")
	}
	for _, s := range []*reading{nil, {nil, n, f.clock}, {f.service.current, nil, f.clock}, {f.service.current, n, nil}} {
		out, err := s.search(context.Background(), "work", ".", "known")
		ownerSearchFailure(t, out, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	}
}

func TestSearchBounds(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		line    uint64
		text    string
		want    bool
	}{
		{"", 1, "", false},
		{"a\t", 1, "", false},
		{"a\x7f", 1, "", false},
		{"\xff", 1, "", false},
		{strings.Repeat("🌊", 1024), 1, "", true},
		{strings.Repeat("🌊", 1025), 1, "", false},
		{strings.Repeat("🌊", 2048), 1, "", false},
		{strings.Repeat("🌊", 2049), 1, "", false},
		{"a", 0, "", false},
		{"a", 1<<53 - 1, strings.Repeat("🌊", 500), true},
		{"a", 1 << 53, "", false},
		{"a", 1, strings.Repeat("🌊", 501), false},
		{"a", 1, "\t", true},
		{"a", 1, "\n", false},
		{"a", 1, "\x7f", false},
		{"a", 1, "\xff", false},
	} {
		f, n := ownerSearchFixture()
		n.search = func(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
			out, err := ownerSearchOutput(ctx, r)
			out.Matches[0].Line, out.Matches[0].Text = tc.line, tc.text
			return out, err
		}
		out, err := f.service.search(context.Background(), "work", ".", tc.pattern)
		if (err == nil) != tc.want || (out != nil) != tc.want {
			t.Errorf("pattern bytes %d, line %d, text bytes %d: %v", len(tc.pattern), tc.line, len(tc.text), err)
		}
	}
}
