package workspace

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/tests/support/files"
)

// Pure authority/adapter doubles. No native filesystem or Task/Chat lifecycle
// claim follows from these tests.
type searchNative struct {
	*native
	calls      int
	request    client.SearchRequest
	result     *client.SearchResponse
	searchErr  error
	searchHook func()
}

func (n *searchNative) Search(ctx context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
	n.calls++
	n.ctx = ctx
	n.request = r
	if n.searchHook != nil {
		n.searchHook()
	}
	if n.searchErr != nil {
		return nil, n.searchErr
	}
	if n.result == nil {
		n.result = &client.SearchResponse{Binding: &client.DirectoryBinding{RelativePath: r.RelativePath, Root: r.Workspace.Root, ApprovedRoot: r.Workspace.ApprovedRoot}, Matches: []client.SearchMatch{{Path: "README.md", Line: 2, Text: "# Known Markdown 🌊"}}}
	}
	return n.result, nil
}
func searchFixture(t *testing.T) (leased, *authorities, *approvals, *searchNative, *clock, SearchQuery) {
	t.Helper()
	_, p, a, n, c, r := fixture(t)
	p.p.Grant.Capabilities = append(p.p.Grant.Capabilities, authority.Search)
	a.a.Capabilities = append(a.a.Capabilities, authority.Search)
	search := &searchNative{native: n}
	binding := authority.Binding{Identity: p.p.Grant.Identity, ParticipantID: "critic", TurnID: "turn"}
	s, err := For(New(Dependencies{Workspace: search, Clock: c}), selectedAccess{access: access{p: p, a: a}, binding: binding})
	if err != nil {
		t.Fatal(err)
	}
	return s, p, a, search, c, SearchQuery{WorkspaceID: r.WorkspaceID, RelativePath: ".", Pattern: "Markdown"}
}
func TestSearchServiceDescriptorAndCorrelation(t *testing.T) {
	s, p, a, n, _, r := searchFixture(t)
	p.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private", RestrictionSource: authority.OwnerRestrictionSource}}
	a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/cache"}}
	ctx := context.WithValue(context.Background(), struct{}{}, "same operation")
	out, err := s.Search(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if n.calls != 1 || n.reads != 0 || n.lists != 0 || n.ctx != ctx || n.request.Pattern != r.Pattern || n.request.Workspace.Root != "/work" || len(n.request.Workspace.DeniedPaths) != 2 || n.request.Workspace.ApprovedRoot.Inode != "2" {
		t.Fatalf("lost native binding: %+v", n)
	}
	if len(out.Matches) != 1 {
		t.Fatalf("lost matches %+v", out)
	}
	out.Matches[0].Text = "changed"
	if n.result.Matches[0].Text == "changed" {
		t.Fatal("response aliases adapter")
	}
	n.request.Workspace.DeniedPaths[0] = "changed"
	if p.p.Grant.ExcludedPaths[0].Path != "/work/private" {
		t.Fatal("descriptor aliases policy")
	}
}
func TestSearchServiceInitialRefusals(t *testing.T) {
	for _, test := range []struct {
		name, code, source string
		change             func(*leased, *authorities, *approvals, *SearchQuery)
	}{
		{"owner", "AUTHORITY_OWNER_MISMATCH", "task-grant", func(s *leased, _ *authorities, _ *approvals, _ *SearchQuery) { s.selected.OwnerID = "other" }},
		{"epoch", "AUTHORITY_TASK_MISMATCH", "task-grant", func(s *leased, _ *authorities, _ *approvals, _ *SearchQuery) { s.selected.TaskEpoch++ }},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(_ *leased, _ *authorities, a *approvals, _ *SearchQuery) { a.a.Generation++ }},
		{"capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(_ *leased, _ *authorities, a *approvals, _ *SearchQuery) { a.a.Capabilities = nil }},
		{"path", "COMPUTER_PATH_INVALID", "task-grant", func(_ *leased, _ *authorities, _ *approvals, r *SearchQuery) { r.RelativePath = "../escape" }},
		{"empty pattern", "WORKSPACE_INVALID_REQUEST", "contract", func(_ *leased, _ *authorities, _ *approvals, r *SearchQuery) { r.Pattern = "" }},
		{"invalid UTF8", "WORKSPACE_INVALID_REQUEST", "contract", func(_ *leased, _ *authorities, _ *approvals, r *SearchQuery) { r.Pattern = string([]byte{255}) }},
		{"UTF16 bound", "WORKSPACE_INVALID_REQUEST", "contract", func(_ *leased, _ *authorities, _ *approvals, r *SearchQuery) {
			r.Pattern = strings.Repeat("🌊", 2049)
		}},
		{"control", "WORKSPACE_INVALID_REQUEST", "contract", func(_ *leased, _ *authorities, _ *approvals, r *SearchQuery) { r.Pattern = "bad\npattern" }},
		{"optional port", "WORKSPACE_HELPER_FAILED", "native-workspace", func(s *leased, _ *authorities, _ *approvals, _ *SearchQuery) { s.workspace = &native{} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, _, r := searchFixture(t)
			test.change(&s, p, a, &r)
			out, err := s.Search(context.Background(), r)
			if out != nil || n.calls != 0 {
				t.Fatal("refusal reached native or disclosed")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
}
func TestSearchServiceFinalDisclosureRefusals(t *testing.T) {
	for _, test := range []struct {
		name, code, source string
		change             func(*authorities, *approvals, *clock)
	}{
		{"revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, _ *approvals, _ *clock) { p.p = nil }},
		{"grant expiry", "AUTHORITY_EXPIRED", "task-grant", func(_ *authorities, _ *approvals, c *clock) { c.now = c.now.Add(time.Hour) }},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(_ *authorities, a *approvals, _ *clock) { a.a.Generation++ }},
		{"native root identity", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(_ *authorities, a *approvals, _ *clock) { a.a.Workspaces[0].RootIdentity.Inode = "3" }},
		{"new policy exclusion", "AUTHORITY_PATH_DENIED", "computer-policy", func(_ *authorities, a *approvals, _ *clock) {
			a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/README.md"}}
		}},
		{"new grant exclusion", "AUTHORITY_PATH_DENIED", "owner-restriction", func(p *authorities, _ *approvals, _ *clock) {
			p.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/README.md", RestrictionSource: authority.OwnerRestrictionSource}}
		}},
		{"capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(_ *authorities, a *approvals, _ *clock) { a.a.Capabilities = nil }},
		{"authority ID", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *authorities, _ *approvals, _ *clock) { p.p.Grant.AuthorityID = "new" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, c, r := searchFixture(t)
			n.searchHook = func() { test.change(p, a, c) }
			out, err := s.Search(context.Background(), r)
			if out != nil || n.calls != 1 {
				t.Fatal("stale bytes disclosed or retried")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
	s, _, _, n, _, r := searchFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	n.searchHook = cancel
	out, err := s.Search(ctx, r)
	if out != nil || n.calls != 1 {
		t.Fatal("cancelled result disclosed")
	}
	expectFailure(t, err, "WORKSPACE_REQUEST_CANCELLED", "native-workspace")
}
func TestSearchServiceNativeRefusalAndMalformedOutput(t *testing.T) {
	s, _, _, n, _, r := searchFixture(t)
	n.searchErr = errors.New("private host detail")
	out, err := s.Search(context.Background(), r)
	if out != nil || n.calls != 1 {
		t.Fatal("retried unknown")
	}
	expectFailure(t, err, "WORKSPACE_HELPER_FAILED", "native-workspace")
	for _, change := range []func(*client.SearchResponse){
		func(o *client.SearchResponse) { o.Binding = nil }, func(o *client.SearchResponse) { o.Binding.ApprovedRoot.Inode = "4" }, func(o *client.SearchResponse) { o.Matches[0].Path = "../escape" }, func(o *client.SearchResponse) { o.Matches[0].Line = 0 }, func(o *client.SearchResponse) { o.Matches[0].Text = "secret\nline" }, func(o *client.SearchResponse) { o.Matches[0].Text = string([]byte{255}) }, func(o *client.SearchResponse) { o.Matches[0].Text = strings.Repeat("🌊", 501) }, func(o *client.SearchResponse) { o.Matches = make([]client.SearchMatch, 101) },
	} {
		s, _, _, n, _, r := searchFixture(t)
		n.result = &client.SearchResponse{Binding: &client.DirectoryBinding{Root: "/work", RelativePath: ".", ApprovedRoot: port.Root{Path: "/work", Device: "1", Inode: "2"}}, Matches: []client.SearchMatch{{Path: "README.md", Line: 1, Text: "note"}}}
		change(n.result)
		out, err := s.Search(context.Background(), r)
		if out != nil {
			t.Fatal("malformed native bytes disclosed")
		}
		expectFailure(t, err, "WORKSPACE_HELPER_FAILED", "native-workspace")
	}
}
func TestSearchServiceExactFileAndIndependentPartialFlags(t *testing.T) {
	s, p, _, n, _, r := searchFixture(t)
	p.p.Grant.Workspaces[0].Mode = authority.Exact
	p.p.Grant.Workspaces[0].Paths = []string{"/work/README.md"}
	r.RelativePath = "README.md"
	n.result = &client.SearchResponse{Binding: &client.DirectoryBinding{Root: "/work", RelativePath: r.RelativePath, ApprovedRoot: port.Root{Path: "/work", Device: "1", Inode: "2"}}, Matches: []client.SearchMatch{}, ScanLimited: true}
	out, err := s.Search(context.Background(), r)
	if err != nil || out == nil || !out.ScanLimited || out.ResultLimited || out.Matches == nil || len(n.request.Workspace.ExactFilePaths) != 1 {
		t.Fatalf("exact/partial result %+v %v", out, err)
	}
	r.RelativePath = "."
	out, err = s.Search(context.Background(), r)
	if out != nil || n.calls != 1 {
		t.Fatal("exact grant widened")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "task-grant")
}

func TestSearchServiceSealsOutputBeforeDisclosureCallback(t *testing.T) {
	s, p, _, n, _, r := searchFixture(t)
	snapshots := 0
	p.hook = func() {
		snapshots++
		if snapshots == 3 {
			n.result.Matches[0].Path = "../escape"
			n.result.Matches[0].Text = "unvalidated"
			n.result.Binding.Root = "/other"
		}
	}
	out, err := s.Search(context.Background(), r)
	if err != nil || out == nil || out.Matches[0].Path != "README.md" || out.Matches[0].Text != "# Known Markdown 🌊" {
		t.Fatalf("aliased native output after validation: %+v %v", out, err)
	}
}

type searchExecutionLease struct {
	selectedAccess
	invalid bool
}

func (a *searchExecutionLease) WithSnapshot(ctx context.Context, id string, inspect func(port.AccessSnapshot) error) error {
	if a.invalid {
		return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	return a.selectedAccess.WithSnapshot(ctx, id, inspect)
}
func TestSearchServiceInvalidatedExecutionLeaseRefusesFinalBytes(t *testing.T) {
	s, p, a, n, c, r := searchFixture(t)
	lease := &searchExecutionLease{selectedAccess: selectedAccess{access: access{p: p, a: a}, binding: s.selected}}
	bound, err := For(New(Dependencies{Workspace: n, Clock: c}), lease)
	if err != nil {
		t.Fatal(err)
	}
	n.searchHook = func() { lease.invalid = true }
	out, err := bound.Search(context.Background(), r)
	if out != nil || n.calls != 1 {
		t.Fatal("invalidated operation disclosed/retried")
	}
	expectFailure(t, err, "AUTHORITY_TASK_MISMATCH", "task-grant")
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
		{strings.Repeat("🌊", 1025), 1, "", true},
		{strings.Repeat("🌊", 2048), 1, "", true},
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
		s, _, _, n, _, r := searchFixture(t)
		r.Pattern = tc.pattern
		n.searchHook = func() {
			w := n.request.Workspace
			n.result = &client.SearchResponse{Binding: &client.DirectoryBinding{RelativePath: ".", Root: w.Root, ApprovedRoot: w.ApprovedRoot}, Matches: []client.SearchMatch{{Path: "README.md", Line: tc.line, Text: tc.text}}}
		}
		out, err := s.Search(context.Background(), r)
		if (err == nil) != tc.want || (out != nil) != tc.want {
			t.Errorf("pattern bytes %d, line %d, text bytes %d: %v", len(tc.pattern), tc.line, len(tc.text), err)
		}
	}
}

// Application collaboration with external policy and native doubles only.
// This is not production transport, native filesystem or current-task evidence.
type searchContractAccess struct {
	p       *authority.Participant
	a       *authority.Approval
	binding authority.Binding
}

func (a *searchContractAccess) Binding() authority.Binding { return a.binding }
func (a *searchContractAccess) WithSnapshot(_ context.Context, _ string, inspect func(port.AccessSnapshot) error) error {
	return inspect(port.AccessSnapshot{Participant: a.p, Approval: a.a})
}

type searchContractNative struct {
	files.Unasked
	result  *client.SearchResponse
	err     error
	calls   int
	hook    func()
	request client.SearchRequest
}

func (*searchContractNative) Read(context.Context, client.ReadRequest) (*client.ReadResponse, error) {
	panic("unexpected read")
}
func (*searchContractNative) List(context.Context, client.ListRequest) (*client.ListResponse, error) {
	panic("unexpected list")
}
func (n *searchContractNative) Search(_ context.Context, r client.SearchRequest) (*client.SearchResponse, error) {
	n.calls++
	n.request = r
	if n.hook != nil {
		n.hook()
	}
	return n.result, n.err
}
func searchContractFixture(t *testing.T) (leased, *searchContractNative, *searchContractAccess, SearchQuery) {
	t.Helper()
	now := time.Unix(1000, 0)
	a := &authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.Search}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: now.Add(time.Hour)}
	identity := authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 4}
	grant, err := authority.Derive(*a, authority.Admission{Identity: identity, AuthorityID: "grant", ComputerID: a.ComputerID, ComputerGeneration: a.Generation, Policy: authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/work", Mode: authority.Subtree, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Search}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: now.Add(time.Minute)}}, now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := authority.Create(*grant, authority.ParticipantAdmission{ParticipantID: "main", Role: authority.Main, MutationOwnership: authority.NoOwnership})
	if err != nil {
		t.Fatal(err)
	}
	access := &searchContractAccess{p: p, a: a, binding: authority.Binding{Identity: identity, ParticipantID: "main", TurnID: "turn"}}
	n := &searchContractNative{result: &client.SearchResponse{Binding: &client.DirectoryBinding{Root: "/work", RelativePath: ".", ApprovedRoot: port.Root{Path: "/work", Device: "1", Inode: "2"}}, Matches: []client.SearchMatch{{Path: "Note with spaces 🌊.md", Line: 2, Text: "# Known Markdown", Truncated: true}}, ResultLimited: true, ScanLimited: true}}
	service, err := For(New(Dependencies{Workspace: n, Clock: fake.Clock{At: now}}), access)
	if err != nil {
		t.Fatal(err)
	}
	return service, n, access, SearchQuery{WorkspaceID: "work", RelativePath: ".", Pattern: "Markdown"}
}
func TestSearchContractMapsIndependentResultsAndCorrelation(t *testing.T) {
	c, n, _, r := searchContractFixture(t)
	out, err := c.Search(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if !out.ResultLimited || !out.ScanLimited || !out.Matches[0].Truncated || out.Matches[0].Line != 2 || out.Matches[0].Path != n.result.Matches[0].Path || n.calls != 1 || n.request.Pattern != r.Pattern {
		t.Fatalf("mapping %+v", out)
	}
	out.Matches[0].Text = "changed"
	if n.result.Matches[0].Text == "changed" {
		t.Fatal("aliased contract result")
	}
	n.result.Matches = []client.SearchMatch{}
	n.result.ResultLimited = false
	n.result.ScanLimited = true
	out, err = c.Search(context.Background(), r)
	if err != nil || out.Matches == nil || len(out.Matches) != 0 || out.ResultLimited || !out.ScanLimited {
		t.Fatalf("lost empty partial: %+v %v", out, err)
	}
}
func TestSearchContractClassifiesFailuresWithoutRetry(t *testing.T) {
	for _, test := range []struct {
		native       error
		code, source string
	}{
		{errors.New("private diagnostic"), "WORKSPACE_HELPER_FAILED", "native-workspace"},
		{authority.Fail("WORKSPACE_RACE_DETECTED", "native-workspace"), "WORKSPACE_RACE_DETECTED", "native-workspace"},
		{authority.Fail("WORKSPACE_SEARCH_TIMEOUT", "native-workspace"), "WORKSPACE_SEARCH_TIMEOUT", "native-workspace"},
		{authority.Fail("WORKSPACE_NOT_TEXT", "native-workspace"), "WORKSPACE_NOT_TEXT", "native-workspace"},
		{authority.Fail("WORKSPACE_FILE_TOO_LARGE", "native-workspace"), "WORKSPACE_FILE_TOO_LARGE", "native-workspace"},
	} {
		c, n, _, r := searchContractFixture(t)
		n.err = test.native
		out, err := c.Search(context.Background(), r)
		var failure *workspacedomain.Failure
		if out != nil || n.calls != 1 || !errors.As(workspacedomain.DisclosedSearch(err), &failure) || failure.Code != test.code || failure.Source != test.source || failure.Retry != "never" {
			t.Fatalf("unsafe refusal: %+v %v", out, err)
		}
	}
	c, n, a, r := searchContractFixture(t)
	n.hook = func() { a.a.Generation++ }
	out, err := c.Search(context.Background(), r)
	var failure *workspacedomain.Failure
	if out != nil || !errors.As(workspacedomain.DisclosedSearch(err), &failure) || failure.Code != "AUTHORITY_COMPUTER_MISMATCH" || n.calls != 1 {
		t.Fatalf("stale disclosure: %+v %v", out, err)
	}
}
