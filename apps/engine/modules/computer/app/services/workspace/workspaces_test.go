package workspace

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/files"
)

type discoveryNative struct {
	files.Unasked
	reads []string
	lists []string
	read  func(clientport.ReadParams) (*clientport.ReadResult, error)
	list  func(clientport.ListParams) (*clientport.ListResult, error)
}

func (n *discoveryNative) Read(_ context.Context, r clientport.ReadParams) (*clientport.ReadResult, error) {
	n.reads = append(n.reads, r.RelativePath)
	if r.Range != nil {
		panic("bootstrap issued a ranged read")
	}
	if n.read != nil {
		return n.read(r)
	}
	return &clientport.ReadResult{
		Text:             "rules",
		Bytes:            5,
		SHA256:           strings.Repeat("a", 64),
		Physical:         testWitness,
		ApprovedPhysical: testWitness,
	}, nil
}
func (n *discoveryNative) List(_ context.Context, r clientport.ListParams) (*clientport.ListResult, error) {
	n.lists = append(n.lists, r.Workspace.WorkspaceID+":"+r.RelativePath)
	out := &clientport.ListResult{Binding: &clientport.DirectoryBinding{
		RelativePath:     r.RelativePath,
		Root:             r.Workspace.Root,
		ApprovedRoot:     r.Workspace.ApprovedRoot,
		Physical:         testWitness,
		ApprovedPhysical: testWitness,
	}}
	if n.list != nil {
		return n.list(r)
	}
	return out, nil
}

// Port double only: reuse injected binding/failure vectors. Native no-list
// behavior and child churn are covered by the root composition witness.
func (n *discoveryNative) Inspect(ctx context.Context, r clientport.ListParams) (*clientport.DirectoryBinding, error) {
	out, err := n.List(ctx, r)
	if err != nil || out == nil {
		return nil, err
	}
	return out.Binding, nil
}

func discoveryFixture(t *testing.T) (fixtureService, *authorities, *approvals, *discoveryNative, *testClock, ListWorkspacesQuery) {
	t.Helper()
	_, p, a, _, c, _ := fixture(t)
	n := &discoveryNative{}
	binding := authority.Binding{
		Identity:      p.p.Grant.Identity,
		ParticipantID: "critic",
		TurnID:        "turn",
	}
	s := fixed(n, c, &selectedAccess{
		access: access{
			p: p,
			a: a,
		},
		binding: binding,
	})
	return s, p, a, n, c, ListWorkspacesQuery{}
}
func TestCatalogueSealedSubtreeIDsOnlyAndTwoCompletePasses(t *testing.T) {
	s, p, a, n, _, r := discoveryFixture(t)
	p.p.Grant.Workspaces = []authority.Scope{{
		WorkspaceID: "second",
		Root:        "/second",
		Mode:        authority.Subtree,
		Access:      authority.ReadAccess,
	}, {
		WorkspaceID: "exact",
		Root:        "/exact",
		Mode:        authority.Exact,
		Access:      authority.ReadAccess,
		Paths:       []string{"/exact/README.md"},
	}, p.p.Grant.Workspaces[0]}
	a.a.Workspaces = append(a.a.Workspaces, authority.ApprovedWorkspace{
		WorkspaceID: "second",
		Root:        "/second",
		Access:      authority.ReadAccess,
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "3",
		},
	}, authority.ApprovedWorkspace{
		WorkspaceID: "approval-only",
		Root:        "/extra",
		Access:      authority.ReadAccess,
	})
	route, asked := &observed{Route: s.Route}, 0
	s.Service.route = selectedStub(func() (capabilityport.ReadRoute, error) { asked++; return route, nil })
	r.Expected = s.selected
	out, err := s.ListWorkspaces(context.Background(), r)
	if err != nil || out == nil {
		t.Fatal(err)
	}
	if asked != 1 || route.catalogues != 1 || len(route.kinds) != 0 || route.expected != s.selected {
		t.Fatal("the two passes did not share one lease", asked, route.catalogues, route.kinds)
	}
	if !slices.Equal(n.lists, []string{"second:.", "work:.", "second:.", "work:."}) || len(n.reads) != 0 || len(out.Workspaces) != 2 || out.Workspaces[0].WorkspaceID != "second" || out.Workspaces[1].WorkspaceID != "work" {
		t.Fatalf("wrong candidates/order: %#v %#v", out, n.lists)
	}
	if out.Consistency != "twice-checked current authority and physical roots; not an atomic filesystem snapshot" || out.Next != "Use the exact workspaceId with computer_workspace_bootstrap before working in that folder. Folder names and paths are not workspace IDs." {
		t.Fatal("lost labels")
	}
}
func twoWorkspaceCatalogue(t *testing.T) (fixtureService, *discoveryNative, ListWorkspacesQuery) {
	t.Helper()
	s, p, a, n, _, r := discoveryFixture(t)
	p.p.Grant.Workspaces = []authority.Scope{{
		WorkspaceID: "second",
		Root:        "/second",
		Mode:        authority.Subtree,
		Access:      authority.ReadAccess,
	}, p.p.Grant.Workspaces[0]}
	a.a.Workspaces = append(a.a.Workspaces, authority.ApprovedWorkspace{
		WorkspaceID: "second",
		Root:        "/second",
		Access:      authority.ReadAccess,
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "3",
		},
	})
	return s, n, r
}

// A refused workspace must not hide the usable ones (owner report 2026-11-25):
// it is reported on its own entry, with the grant's root, while the usable entry
// keeps its verified root and the writable-by-others mark.
func TestCatalogueReportsRefusedWorkspaceBesideUsableOne(t *testing.T) {
	s, n, r := twoWorkspaceCatalogue(t)
	n.list = func(q clientport.ListParams) (*clientport.ListResult, error) {
		if q.Workspace.WorkspaceID == "second" {
			return nil, &domain.AuthorityFailure{
				Code:   "WORKSPACE_PATH_REFUSED",
				Source: "native-workspace",
				Retry:  "never",
				Stage:  "root",
				Reason: "unsafe_root",
			}
		}
		return &clientport.ListResult{Binding: &clientport.DirectoryBinding{
			RelativePath:     q.RelativePath,
			Root:             q.Workspace.Root,
			ApprovedRoot:     q.Workspace.ApprovedRoot,
			WritableByOthers: true,
		}}, nil
	}
	out, err := s.ListWorkspaces(context.Background(), r)
	if err != nil || out == nil || len(out.Workspaces) != 2 {
		t.Fatalf("refused workspace hid the catalogue: %+v %v", out, err)
	}
	refused, usable := out.Workspaces[0], out.Workspaces[1]
	if refused.WorkspaceID != "second" || refused.Refusal != (CatalogueRefusal{
		Code:   "WORKSPACE_PATH_REFUSED",
		Source: "native-workspace",
		Stage:  "root",
		Reason: "unsafe_root",
	}) || refused.Root != "" || refused.ApprovedRoot != (workspace.Root{}) || refused.WritableByOthers {
		t.Fatalf("wrong refused entry: %+v", refused)
	}
	if usable.WorkspaceID != "work" || usable.Refusal.Refused() || usable.Root != "/work" || !usable.WritableByOthers {
		t.Fatalf("wrong usable entry: %+v", usable)
	}
	if !slices.Equal(n.lists, []string{"second:.", "work:.", "second:.", "work:."}) {
		t.Fatalf("catalogue skipped the twice-checked passes: %v", n.lists)
	}
}

func TestCatalogueRefusalWithoutSafeDiagnosticDropsStageAndReason(t *testing.T) {
	s, n, r := twoWorkspaceCatalogue(t)
	n.list = func(q clientport.ListParams) (*clientport.ListResult, error) {
		if q.Workspace.WorkspaceID == "second" {
			return nil, &domain.AuthorityFailure{
				Code:   "WORKSPACE_PATH_REFUSED",
				Source: "native-workspace",
				Retry:  "never",
				Stage:  "root",
				Reason: "/Users/private/path",
			}
		}
		return &clientport.ListResult{Binding: &clientport.DirectoryBinding{
			RelativePath: q.RelativePath,
			Root:         q.Workspace.Root,
			ApprovedRoot: q.Workspace.ApprovedRoot,
		}}, nil
	}
	out, err := s.ListWorkspaces(context.Background(), r)
	if err != nil || out == nil || out.Workspaces[0].Refusal != (CatalogueRefusal{
		Code:   "WORKSPACE_PATH_REFUSED",
		Source: "native-workspace",
	}) {
		t.Fatalf("unsafe diagnostic crossed: %+v %v", out, err)
	}
}

// A refusal that changes between the two complete passes is as unstable as a
// changed root: the whole collection is discarded.
func TestCatalogueRefusalChangingBetweenPassesDiscardsCollection(t *testing.T) {
	s, n, r := twoWorkspaceCatalogue(t)
	calls := 0
	n.list = func(q clientport.ListParams) (*clientport.ListResult, error) {
		if q.Workspace.WorkspaceID == "second" {
			if calls++; calls == 1 {
				return nil, authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace")
			}
		}
		return &clientport.ListResult{Binding: &clientport.DirectoryBinding{
			RelativePath: q.RelativePath,
			Root:         q.Workspace.Root,
			ApprovedRoot: q.Workspace.ApprovedRoot,
		}}, nil
	}
	out, err := s.ListWorkspaces(context.Background(), r)
	if out != nil {
		t.Fatal("unstable refusal published")
	}
	expectFailure(t, err, "COMPUTER_WORKSPACE_CONTEXT_CHANGED", "contract")
}

// Only a refusal about the one folder is per entry. A helper failure or a lost
// authority still fails the call, as before.
func TestCatalogueOtherFailuresStillFailTheWholeCall(t *testing.T) {
	for _, code := range []string{"WORKSPACE_HELPER_FAILED", "WORKSPACE_RACE_DETECTED", "WORKSPACE_INVALID_REQUEST"} {
		s, n, r := twoWorkspaceCatalogue(t)
		n.list = func(q clientport.ListParams) (*clientport.ListResult, error) {
			if q.Workspace.WorkspaceID == "second" {
				return nil, authority.Fail(code, "native-workspace")
			}
			return &clientport.ListResult{Binding: &clientport.DirectoryBinding{
				RelativePath: q.RelativePath,
				Root:         q.Workspace.Root,
				ApprovedRoot: q.Workspace.ApprovedRoot,
			}}, nil
		}
		out, err := s.ListWorkspaces(context.Background(), r)
		if out != nil {
			t.Fatalf("%s: partial catalogue", code)
		}
		expectFailure(t, err, code, "native-workspace")
	}
}
func TestCatalogueBoundsBeforeAnyNativeIO(t *testing.T) {
	for _, test := range []struct {
		name string
		ids  []string
	}{
		{"empty ID", []string{""}}, {"duplicate", []string{"work", "work"}}, {"over UTF16 bound", []string{strings.Repeat("😀", 61)}}, {"invalid UTF8", []string{string([]byte{255})}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, p, _, n, _, r := discoveryFixture(t)
			p.p.Grant.Workspaces = nil
			for _, id := range test.ids {
				p.p.Grant.Workspaces = append(p.p.Grant.Workspaces, authority.Scope{
					WorkspaceID: id,
					Root:        "/work",
					Mode:        authority.Subtree,
					Access:      authority.ReadAccess,
				})
			}
			out, err := s.ListWorkspaces(context.Background(), r)
			if out != nil || len(n.lists) != 0 {
				t.Fatal("invalid catalogue reached IO")
			}
			expectFailure(t, err, "COMPUTER_WORKSPACE_CATALOGUE_INVALID", "contract")
		})
	}
	s, p, _, n, _, r := discoveryFixture(t)
	for i := 1; i < 33; i++ {
		p.p.Grant.Workspaces = append(p.p.Grant.Workspaces, authority.Scope{
			WorkspaceID: fmt.Sprint(i),
			Root:        "/work",
			Mode:        authority.Subtree,
		})
	}
	out, err := s.ListWorkspaces(context.Background(), r)
	if out != nil || len(n.lists) != 0 {
		t.Fatal("33 candidates reached IO")
	}
	expectFailure(t, err, "COMPUTER_WORKSPACE_CATALOGUE_INVALID", "contract")
	s, p, _, _, _, r = discoveryFixture(t)
	p.p.Grant.Workspaces = nil
	out, err = s.ListWorkspaces(context.Background(), r)
	if err != nil || out == nil || out.Workspaces == nil || len(out.Workspaces) != 0 {
		t.Fatalf("empty catalogue: %v", err)
	}
}
func TestEmptyCatalogueStillRequiresCurrentFinalAuthority(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		source string
		change func(*authorities, *approvals, *testClock)
	}{
		{"expiry", "AUTHORITY_EXPIRED", "task-grant", func(_ *authorities, _ *approvals, c *testClock) { c.now = c.now.Add(time.Hour) }},
		{"revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, _ *approvals, _ *testClock) { p.p = nil }},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(_ *authorities, a *approvals, _ *testClock) { a.a.Generation++ }},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, c, r := discoveryFixture(t)
			p.p.Grant.Workspaces = nil
			calls := 0
			p.hook = func() {
				calls++
				if calls == 2 {
					test.change(p, a, c)
				}
			}
			out, err := s.ListWorkspaces(context.Background(), r)
			if out != nil || len(n.lists) != 0 {
				t.Fatal("stale empty catalogue disclosed")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
}
func TestCatalogueRefusalDiscardsEarlierRootsWithoutRetry(t *testing.T) {
	s, _, _, n, _, r := discoveryFixture(t)
	n.list = func(q clientport.ListParams) (*clientport.ListResult, error) {
		if len(n.lists) == 2 {
			return nil, authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace")
		}
		return &clientport.ListResult{Binding: &clientport.DirectoryBinding{
			RelativePath: q.RelativePath,
			Root:         q.Workspace.Root,
			ApprovedRoot: q.Workspace.ApprovedRoot,
		}}, nil
	}
	out, err := s.ListWorkspaces(context.Background(), r)
	if out != nil || len(n.lists) != 2 {
		t.Fatal("partial catalogue or retry")
	}
	expectFailure(t, err, "WORKSPACE_ROOT_CHANGED", "native-workspace")
}
func TestDiscoveryRequiresSelectedExecutionAndMatchingCaller(t *testing.T) {
	for _, test := range []struct {
		code   string
		source string
		change func(*authority.Binding)
	}{
		{"AUTHORITY_TASK_MISMATCH", "task-grant", func(b *authority.Binding) { b.SessionID = "other" }},
		{"AUTHORITY_TASK_MISMATCH", "task-grant", func(b *authority.Binding) { b.TaskID = "other" }},
		{"AUTHORITY_TASK_MISMATCH", "task-grant", func(b *authority.Binding) { b.TaskEpoch++ }},
		{"COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(b *authority.Binding) { b.ParticipantID = "other" }},
		{"AUTHORITY_OWNER_MISMATCH", "task-grant", func(b *authority.Binding) { b.OwnerID = "other" }},
	} {
		s, _, _, n, _, r := discoveryFixture(t)
		test.change(&s.Access.(*selectedAccess).binding)
		out, err := s.ListWorkspaces(context.Background(), r)
		if out != nil || len(n.lists) != 0 {
			t.Fatal("a foreign lease was admitted")
		}
		expectFailure(t, err, test.code, test.source)
	}
}

func TestNewForExecutionRejectsIncompleteBindingAndCapturesItOnce(t *testing.T) {
	for _, change := range []func(*authority.Binding){
		func(b *authority.Binding) { b.OwnerID = "" }, func(b *authority.Binding) { b.SessionID = "" }, func(b *authority.Binding) { b.TaskID = "" }, func(b *authority.Binding) { b.ParticipantID = "" }, func(b *authority.Binding) { b.TurnID = "" },
		func(b *authority.Binding) { b.OwnerID = strings.Repeat("x", 81) },
		func(b *authority.Binding) { b.TurnID = strings.Repeat("😀", 61) },
		func(b *authority.Binding) { b.SessionID = string([]byte{255}) },
	} {
		s, p, a, _, _, _ := discoveryFixture(t)
		binding := s.selected
		change(&binding)
		_, err := s.bind(s.Route, selectedAccess{
			access: access{
				p: p,
				a: a,
			},
			binding: binding,
		}, nil)
		expectAdmission(t, err, "AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	s, p, a, _, c, _ := discoveryFixture(t)
	lease := &selectedAccess{
		access: access{
			p: p,
			a: a,
		},
		binding: s.selected,
	}
	for _, missing := range []*Service{nil, New(Deps{Clock: c}), New(Deps{Route: selectedStub(s.Current)})} {
		_, err := missing.ListWorkspaces(context.Background(), ListWorkspacesQuery{})
		expectAdmission(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	_, err := s.bind(s.Route, nil, nil)
	expectAdmission(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	// The captured binding cannot be changed by mutation of the lease value.
	bound, err := s.bind(s.Route, lease, nil)
	if err != nil {
		t.Fatal(err)
	}
	lease.binding.TurnID = "other"
	if out, err := bound.catalogue(context.Background()); err != nil || out == nil || bound.selected != s.selected {
		t.Fatal("binding value aliases caller")
	}
}
func TestCatalogueAccepts32CandidatesAndUTF16Boundary(t *testing.T) {
	s, p, a, n, _, r := discoveryFixture(t)
	p.p.Grant.Workspaces = nil
	a.a.Workspaces = nil
	for i := 0; i < 32; i++ {
		id := fmt.Sprint(i)
		if i == 0 {
			id = strings.Repeat("😀", 60)
		}
		p.p.Grant.Workspaces = append(p.p.Grant.Workspaces, authority.Scope{
			WorkspaceID: id,
			Root:        "/work",
			Mode:        authority.Subtree,
			Access:      authority.ReadAccess,
		})
		a.a.Workspaces = append(a.a.Workspaces, authority.ApprovedWorkspace{
			WorkspaceID: id,
			Root:        "/work",
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		})
	}
	out, err := s.ListWorkspaces(context.Background(), r)
	if err != nil || out == nil || len(out.Workspaces) != 32 || len(n.lists) != 64 {
		t.Fatalf("boundary refused: %v", err)
	}
}
func TestCatalogueChangesBetweenCompletePassesDiscardCollection(t *testing.T) {
	s, p, _, n, _, r := discoveryFixture(t)
	calls := 0
	p.hook = func() {
		calls++
		if calls == 4 {
			p.p.Grant.Workspaces[0].Root = "/work/sub"
		}
	}
	out, err := s.ListWorkspaces(context.Background(), r)
	if out != nil || len(n.lists) != 2 {
		t.Fatal("changed context collected")
	}
	expectFailure(t, err, "COMPUTER_WORKSPACE_CONTEXT_CHANGED", "contract")
}

func TestCatalogueRequiresInspectionRatherThanFallingBackToList(t *testing.T) {
	s, _, _, n, _, _ := fixture(t)
	n.list.Entries = []string{"unused"}
	out, err := s.ListWorkspaces(context.Background(), ListWorkspacesQuery{})
	if out != nil || n.lists != 0 {
		t.Fatal("missing inspector fell back to enumeration")
	}
	expectFailure(t, err, "WORKSPACE_HELPER_FAILED", "native-workspace")
}

// testWitness is the live root identity a port double reports for every
// open, so one operation's phases agree on a single physical tree.
var testWitness = workspace.Root{
	Path:   "/work",
	Device: "1",
	Inode:  "2",
}
