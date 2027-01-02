package workspace

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/tests/support/files"
)

// Pure authority/adapter doubles. No native filesystem or Task/Chat lifecycle
// claim follows from these tests.
type searchNative struct {
	*native
	calls      int
	request    clientport.SearchParams
	result     *clientport.SearchResult
	searchErr  error
	searchHook func()
}

func (n *searchNative) Search(ctx context.Context, r clientport.SearchParams) (*clientport.SearchResult, error) {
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
		n.result = &clientport.SearchResult{
			Binding: &clientport.DirectoryBinding{
				RelativePath: r.RelativePath,
				Root:         r.Workspace.Root,
				ApprovedRoot: r.Workspace.ApprovedRoot,
			},
			Matches: []workspace.Match{{
				Path: "README.md",
				Line: 2,
				Text: "# Known Markdown 🌊",
			}},
		}
	}
	return n.result, nil
}
func searchFixture(t *testing.T) (fixtureService, *authorities, *approvals, *searchNative, *testClock, SearchFilesQuery) {
	t.Helper()
	_, p, a, n, c, r := fixture(t)
	p.p.Grant.Capabilities = append(p.p.Grant.Capabilities, authority.Search)
	a.a.Capabilities = append(a.a.Capabilities, authority.Search)
	search := &searchNative{native: n}
	binding := authority.Binding{
		Identity:      p.p.Grant.Identity,
		ParticipantID: "critic",
		TurnID:        "turn",
	}
	s := fixed(search, c, &selectedAccess{
		access: access{
			p: p,
			a: a,
		},
		binding: binding,
	})
	return s, p, a, search, c, SearchFilesQuery{
		WorkspaceID:  r.WorkspaceID,
		RelativePath: ".",
		Pattern:      "Markdown",
	}
}
func TestSearchServiceDescriptorAndCorrelation(t *testing.T) {
	s, p, a, n, _, r := searchFixture(t)
	p.p.Grant.ExcludedPaths = []authority.Exclusion{{
		WorkspaceID:       "work",
		Path:              "/work/private",
		RestrictionSource: authority.OwnerRestrictionSource,
	}}
	a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/cache"}}
	ctx := context.WithValue(context.Background(), struct{}{}, "same operation")
	out, err := s.SearchFiles(ctx, r)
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
		name   string
		code   string
		source string
		change func(*fixtureService, *authorities, *approvals, *SearchFilesQuery)
	}{
		{"owner", "AUTHORITY_OWNER_MISMATCH", "task-grant", func(s *fixtureService, _ *authorities, _ *approvals, _ *SearchFilesQuery) {
			s.Access.(*selectedAccess).binding.OwnerID = "other"
		}},
		{"epoch", "AUTHORITY_TASK_MISMATCH", "task-grant", func(s *fixtureService, _ *authorities, _ *approvals, _ *SearchFilesQuery) {
			s.Access.(*selectedAccess).binding.TaskEpoch++
		}},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(_ *fixtureService, _ *authorities, a *approvals, _ *SearchFilesQuery) { a.a.Generation++ }},
		{"capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(_ *fixtureService, _ *authorities, a *approvals, _ *SearchFilesQuery) { a.a.Capabilities = nil }},
		{"path", "COMPUTER_PATH_INVALID", "task-grant", func(_ *fixtureService, _ *authorities, _ *approvals, r *SearchFilesQuery) {
			r.RelativePath = "../escape"
		}},
		{"empty pattern", "WORKSPACE_INVALID_REQUEST", "contract", func(_ *fixtureService, _ *authorities, _ *approvals, r *SearchFilesQuery) { r.Pattern = "" }},
		{"invalid UTF8", "WORKSPACE_INVALID_REQUEST", "contract", func(_ *fixtureService, _ *authorities, _ *approvals, r *SearchFilesQuery) {
			r.Pattern = string([]byte{255})
		}},
		{"UTF16 bound", "WORKSPACE_INVALID_REQUEST", "contract", func(_ *fixtureService, _ *authorities, _ *approvals, r *SearchFilesQuery) {
			r.Pattern = strings.Repeat("🌊", 2049)
		}},
		{"control", "WORKSPACE_INVALID_REQUEST", "contract", func(_ *fixtureService, _ *authorities, _ *approvals, r *SearchFilesQuery) { r.Pattern = "bad\npattern" }},
		{"optional port", "WORKSPACE_HELPER_FAILED", "native-workspace", func(s *fixtureService, _ *authorities, _ *approvals, _ *SearchFilesQuery) { s.Files = &native{} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, _, r := searchFixture(t)
			test.change(&s, p, a, &r)
			out, err := s.SearchFiles(context.Background(), r)
			if out != nil || n.calls != 0 {
				t.Fatal("refusal reached native or disclosed")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
}
func TestSearchServiceFinalDisclosureRefusals(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		source string
		change func(*authorities, *approvals, *testClock)
	}{
		{"revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, _ *approvals, _ *testClock) { p.p = nil }},
		{"grant expiry", "AUTHORITY_EXPIRED", "task-grant", func(_ *authorities, _ *approvals, c *testClock) { c.now = c.now.Add(time.Hour) }},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(_ *authorities, a *approvals, _ *testClock) { a.a.Generation++ }},
		{"native root identity", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(_ *authorities, a *approvals, _ *testClock) { a.a.Workspaces[0].RootIdentity.Inode = "3" }},
		{"new policy exclusion", "AUTHORITY_PATH_DENIED", "computer-policy", func(_ *authorities, a *approvals, _ *testClock) {
			a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/README.md"}}
		}},
		{"new grant exclusion", "AUTHORITY_PATH_DENIED", "owner-restriction", func(p *authorities, _ *approvals, _ *testClock) {
			p.p.Grant.ExcludedPaths = []authority.Exclusion{{
				WorkspaceID:       "work",
				Path:              "/work/README.md",
				RestrictionSource: authority.OwnerRestrictionSource,
			}}
		}},
		{"capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(_ *authorities, a *approvals, _ *testClock) { a.a.Capabilities = nil }},
		{"authority ID", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *authorities, _ *approvals, _ *testClock) { p.p.Grant.AuthorityID = "new" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, c, r := searchFixture(t)
			n.searchHook = func() { test.change(p, a, c) }
			out, err := s.SearchFiles(context.Background(), r)
			if out != nil || n.calls != 1 {
				t.Fatal("stale bytes disclosed or retried")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
	s, _, _, n, _, r := searchFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	n.searchHook = cancel
	out, err := s.SearchFiles(ctx, r)
	if out != nil || n.calls != 1 {
		t.Fatal("cancelled result disclosed")
	}
	expectFailure(t, err, "WORKSPACE_REQUEST_CANCELLED", "native-workspace")
}
func TestSearchServiceNativeRefusalAndMalformedOutput(t *testing.T) {
	s, _, _, n, _, r := searchFixture(t)
	n.searchErr = errors.New("private host detail")
	out, err := s.SearchFiles(context.Background(), r)
	if out != nil || n.calls != 1 {
		t.Fatal("retried unknown")
	}
	expectFailure(t, err, "WORKSPACE_HELPER_FAILED", "native-workspace")
	for _, change := range []func(*clientport.SearchResult){
		func(o *clientport.SearchResult) { o.Binding = nil }, func(o *clientport.SearchResult) { o.Binding.ApprovedRoot.Inode = "4" }, func(o *clientport.SearchResult) { o.Matches[0].Path = "../escape" }, func(o *clientport.SearchResult) { o.Matches[0].Line = 0 }, func(o *clientport.SearchResult) { o.Matches[0].Text = "secret\nline" }, func(o *clientport.SearchResult) { o.Matches[0].Text = string([]byte{255}) }, func(o *clientport.SearchResult) { o.Matches[0].Text = strings.Repeat("🌊", 501) }, func(o *clientport.SearchResult) { o.Matches = make([]workspace.Match, 101) },
	} {
		s, _, _, n, _, r := searchFixture(t)
		n.result = &clientport.SearchResult{
			Binding: &clientport.DirectoryBinding{
				Root:         "/work",
				RelativePath: ".",
				ApprovedRoot: workspace.Root{
					Path:   "/work",
					Device: "1",
					Inode:  "2",
				},
			},
			Matches: []workspace.Match{{
				Path: "README.md",
				Line: 1,
				Text: "note",
			}},
		}
		change(n.result)
		out, err := s.SearchFiles(context.Background(), r)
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
	n.result = &clientport.SearchResult{
		Binding: &clientport.DirectoryBinding{
			Root:         "/work",
			RelativePath: r.RelativePath,
			ApprovedRoot: workspace.Root{
				Path:   "/work",
				Device: "1",
				Inode:  "2",
			},
		},
		Matches:     []workspace.Match{},
		ScanLimited: true,
	}
	out, err := s.SearchFiles(context.Background(), r)
	if err != nil || out == nil || !out.ScanLimited || out.ResultLimited || out.Matches == nil || len(n.request.Workspace.ExactFilePaths) != 1 {
		t.Fatalf("exact/partial result %+v %v", out, err)
	}
	r.RelativePath = "."
	out, err = s.SearchFiles(context.Background(), r)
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
	out, err := s.SearchFiles(context.Background(), r)
	if err != nil || out == nil || out.Matches[0].Path != "README.md" || out.Matches[0].Text != "# Known Markdown 🌊" {
		t.Fatalf("aliased native output after validation: %+v %v", out, err)
	}
}

type searchExecutionLease struct {
	selectedAccess
	invalid bool
}

func (a *searchExecutionLease) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	if a.invalid {
		return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	return a.selectedAccess.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: id,
		Inspect:       inspect,
	})
}
func TestSearchServiceInvalidatedExecutionLeaseRefusesFinalBytes(t *testing.T) {
	s, p, a, n, c, r := searchFixture(t)
	lease := &searchExecutionLease{selectedAccess: selectedAccess{
		access: access{
			p: p,
			a: a,
		},
		binding: s.selected,
	}}
	bound := fixed(n, c, lease)
	n.searchHook = func() { lease.invalid = true }
	out, err := bound.SearchFiles(context.Background(), r)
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
			n.result = &clientport.SearchResult{
				Binding: &clientport.DirectoryBinding{
					RelativePath: ".",
					Root:         w.Root,
					ApprovedRoot: w.ApprovedRoot,
				},
				Matches: []workspace.Match{{
					Path: "README.md",
					Line: tc.line,
					Text: tc.text,
				}},
			}
		}
		out, err := s.SearchFiles(context.Background(), r)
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
func (a *searchContractAccess) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	inspect := params.Inspect

	return inspect(authority.Snapshot{
		Participant: a.p,
		Approval:    a.a,
	})
}

type searchContractNative struct {
	files.Unasked
	result  *clientport.SearchResult
	err     error
	calls   int
	hook    func()
	request clientport.SearchParams
}

func (*searchContractNative) Read(context.Context, clientport.ReadParams) (*clientport.ReadResult, error) {
	panic("unexpected read")
}
func (*searchContractNative) List(context.Context, clientport.ListParams) (*clientport.ListResult, error) {
	panic("unexpected list")
}
func (n *searchContractNative) Search(_ context.Context, r clientport.SearchParams) (*clientport.SearchResult, error) {
	n.calls++
	n.request = r
	if n.hook != nil {
		n.hook()
	}
	return n.result, n.err
}
func searchContractFixture(t *testing.T) (fixtureService, *searchContractNative, *searchContractAccess, SearchFilesQuery) {
	t.Helper()
	now := time.Unix(1000, 0)
	a := &authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/work",
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		}},
		Capabilities: []authority.Capability{authority.Search},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    now.Add(time.Hour),
	}
	identity := authority.Identity{
		OwnerID:   "owner",
		SessionID: "session",
		TaskID:    "task",
		TaskEpoch: 4,
	}
	grant, err := authority.Derive(*a, authority.Admission{
		Identity:           identity,
		AuthorityID:        "grant",
		ComputerID:         a.ComputerID,
		ComputerGeneration: a.Generation,
		Policy: authority.Policy{
			Workspaces: []authority.Scope{{
				WorkspaceID: "work",
				Root:        "/work",
				Mode:        authority.Subtree,
				Access:      authority.ReadAccess,
			}},
			Capabilities: []authority.Capability{authority.Search},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
			ExpiresAt:    now.Add(time.Minute),
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := authority.Create(*grant, authority.ParticipantAdmission{
		ParticipantID:     "main",
		Role:              authority.Main,
		MutationOwnership: authority.NoOwnership,
	})
	if err != nil {
		t.Fatal(err)
	}
	access := &searchContractAccess{
		p: p,
		a: a,
		binding: authority.Binding{
			Identity:      identity,
			ParticipantID: "main",
			TurnID:        "turn",
		},
	}
	n := &searchContractNative{result: &clientport.SearchResult{
		Binding: &clientport.DirectoryBinding{
			Root:         "/work",
			RelativePath: ".",
			ApprovedRoot: workspace.Root{
				Path:   "/work",
				Device: "1",
				Inode:  "2",
			},
		},
		Matches: []workspace.Match{{
			Path:      "Note with spaces 🌊.md",
			Line:      2,
			Text:      "# Known Markdown",
			Truncated: true,
		}},
		ResultLimited: true,
		ScanLimited:   true,
	}}
	service := fixed(n, fake.Clock{At: now}, access)
	return service, n, access, SearchFilesQuery{
		WorkspaceID:  "work",
		RelativePath: ".",
		Pattern:      "Markdown",
	}
}
func TestSearchContractMapsIndependentResultsAndCorrelation(t *testing.T) {
	c, n, _, r := searchContractFixture(t)
	out, err := c.SearchFiles(context.Background(), r)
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
	n.result.Matches = []workspace.Match{}
	n.result.ResultLimited = false
	n.result.ScanLimited = true
	out, err = c.SearchFiles(context.Background(), r)
	if err != nil || out.Matches == nil || len(out.Matches) != 0 || out.ResultLimited || !out.ScanLimited {
		t.Fatalf("lost empty partial: %+v %v", out, err)
	}
}
func TestSearchContractClassifiesFailuresWithoutRetry(t *testing.T) {
	for _, test := range []struct {
		native error
		code   string
		source string
	}{
		{errors.New("private diagnostic"), "WORKSPACE_HELPER_FAILED", "native-workspace"},
		{authority.Fail("WORKSPACE_RACE_DETECTED", "native-workspace"), "WORKSPACE_RACE_DETECTED", "native-workspace"},
		{authority.Fail("WORKSPACE_SEARCH_TIMEOUT", "native-workspace"), "WORKSPACE_SEARCH_TIMEOUT", "native-workspace"},
		{authority.Fail("WORKSPACE_NOT_TEXT", "native-workspace"), "WORKSPACE_NOT_TEXT", "native-workspace"},
		{authority.Fail("WORKSPACE_FILE_TOO_LARGE", "native-workspace"), "WORKSPACE_FILE_TOO_LARGE", "native-workspace"},
	} {
		c, n, _, r := searchContractFixture(t)
		n.err = test.native
		out, err := c.SearchFiles(context.Background(), r)
		var failure *domain.WorkspaceFailure
		if out != nil || n.calls != 1 || !errors.As(workspace.DisclosedSearch(err), &failure) || failure.Code != test.code || failure.Source != test.source || failure.Retry != "never" {
			t.Fatalf("unsafe refusal: %+v %v", out, err)
		}
	}
	c, n, a, r := searchContractFixture(t)
	n.hook = func() { a.a.Generation++ }
	out, err := c.SearchFiles(context.Background(), r)
	var failure *domain.WorkspaceFailure
	if out != nil || !errors.As(workspace.DisclosedSearch(err), &failure) || failure.Code != "AUTHORITY_COMPUTER_MISMATCH" || n.calls != 1 {
		t.Fatalf("stale disclosure: %+v %v", out, err)
	}
}
