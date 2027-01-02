package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// Test doubles prove policy/disclosure only, never native filesystem facts.
type authorities struct {
	p    *authority.Participant
	err  error
	hook func()
}

type approvals struct {
	a    *authority.Approval
	err  error
	hook func()
}

// This double models one coherent snapshot callback, never two awaited Gets.
type access struct {
	p *authorities
	a *approvals
}

func (store access) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	inspect := params.Inspect

	if store.p.hook != nil {
		store.p.hook()
	}
	if store.a.hook != nil {
		store.a.hook()
	}
	if store.p.err != nil {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if store.a.err != nil {
		return authority.Fail("COMPUTER_APPROVAL_STORE_UNAVAILABLE", "authority-store")
	}
	return inspect(authority.Snapshot{
		Participant: store.p.p,
		Approval:    store.a.a,
	})
}

type testClock struct {
	now time.Time
}

func (c *testClock) Now() time.Time { return c.now }

type native struct {
	files.Unasked
	reads       int
	lists       int
	readRequest clientport.ReadParams
	listRequest clientport.ListParams
	hook        func()
	err         error
	bindErr     error
	read        *clientport.ReadResult
	list        *clientport.ListResult
	ctx         context.Context
}

func (n *native) Read(ctx context.Context, r clientport.ReadParams) (*clientport.ReadResult, error) {
	n.reads++
	n.readRequest = r
	n.ctx = ctx
	if n.hook != nil {
		n.hook()
	}
	return n.read, n.err
}

func (n *native) AuthorizeReadDiagnostic(context.Context, clientport.ReadParams) error { return nil }

func (n *native) BindReadDiagnostic(params clientport.BindReadDiagnosticParams) (string, error) {
	value := params.Snapshot

	if n.bindErr != nil {
		return "", n.bindErr
	}
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%#v", value))), nil
}

func (n *native) List(ctx context.Context, r clientport.ListParams) (*clientport.ListResult, error) {
	n.lists++
	n.listRequest = r
	n.ctx = ctx
	if n.hook != nil {
		n.hook()
	}
	return n.list, n.err
}

func fixture(t *testing.T) (fixtureService, *authorities, *approvals, *native, *testClock, ReadFileQuery) {
	t.Helper()
	c := &testClock{now: time.Unix(1000, 0)}
	a := &approvals{a: &authority.Approval{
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
		Capabilities: []authority.Capability{authority.Read, authority.List},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    c.now.Add(time.Hour),
	}}
	g, err := authority.Derive(*a.a, authority.Admission{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 4,
		},
		AuthorityID:        "grant",
		ComputerID:         "computer",
		ComputerGeneration: 3,
		Policy: authority.Policy{
			Workspaces: []authority.Scope{{
				WorkspaceID: "work",
				Root:        "/work",
				Mode:        authority.Subtree,
				Access:      authority.ReadAccess,
			}},
			Capabilities: []authority.Capability{authority.Read, authority.List},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
			ExpiresAt:    c.now.Add(time.Minute),
		},
	}, c.now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := authority.Create(*g, authority.ParticipantAdmission{
		ParticipantID:     "critic",
		Role:              authority.Critic,
		MutationOwnership: authority.NoOwnership,
	})
	if err != nil {
		t.Fatal(err)
	}
	repo := &authorities{p: p}
	n := &native{
		read: &clientport.ReadResult{
			Text:   "private text",
			Bytes:  12,
			SHA256: "digest",
		},
		list: &clientport.ListResult{Entries: []string{"readme"}},
	}
	binding := authority.Binding{
		Identity:      p.Grant.Identity,
		ParticipantID: "critic",
		TurnID:        "turn",
	}
	s := fixed(n, c, &selectedAccess{
		access: access{
			p: repo,
			a: a,
		},
		binding: binding,
	})
	return s, repo, a, n, c, ReadFileQuery{
		WorkspaceID:  "work",
		RelativePath: "readme",
	}
}

func expectFailure(t *testing.T, err error, code, source string) {
	t.Helper()
	var f *domain.AuthorityFailure
	if !errors.As(err, &f) || f.Code != code || f.Source != source || f.Retry != "never" {
		t.Fatalf("got %v, want %s from %s", err, code, source)
	}
}

type unbound struct {
	*native
}

func (unbound) BindReadDiagnostic(clientport.BindReadDiagnosticParams) (string, error) {
	return "not-a-digest", nil
}

// diagnostic is the binding AuthorizeReadDiagnostic disclosed, empty when it
// disclosed nothing.
func diagnostic(s fixtureService, r ReadFileQuery) (string, error) {
	out, err := s.AuthorizeReadDiagnostic(context.Background(), AuthorizeReadDiagnosticQuery(r))
	if out == nil {
		return "", err
	}
	return out.Binding, err
}

func listRequest(r ReadFileQuery) ListEntriesQuery {
	return ListEntriesQuery{
		WorkspaceID:  r.WorkspaceID,
		RelativePath: ".",
	}
}

// Policy-only selected lease double. Native state and real Task/Chat are not
// proved here; native Store + fixed lease integration vectors live in infra.
type selectedAccess struct {
	access
	binding authority.Binding
}

func (a selectedAccess) Binding() authority.Binding { return a.binding }

func TestDiagnosticBindingChangesWithGrantAndTarget(t *testing.T) {
	s, p, a, _, _, r := fixture(t)
	first, err := diagnostic(s, r)
	if err != nil {
		t.Fatal(err)
	}
	p.p.Grant.AuthorityID = "new-grant"
	second, err := diagnostic(s, r)
	if err != nil || first == second {
		t.Fatal("grant replacement did not change binding")
	}
	r.RelativePath = "another"
	third, err := diagnostic(s, r)
	if err != nil || second == third {
		t.Fatal("target replacement did not change binding")
	}
	a.a.Workspaces[0].RootIdentity.Inode = "3"
	fourth, err := diagnostic(s, r)
	if err != nil || fourth == third {
		t.Fatal("root replacement did not change binding")
	}
}

func TestChangedGrantExclusionKeepsItsOwnProvenance(t *testing.T) {
	s, p, _, n, _, request := fixture(t)
	p.p.Grant.ExcludedPaths = []authority.Exclusion{{
		WorkspaceID:       "work",
		Path:              "/work/cache",
		RestrictionSource: authority.ComputerApprovalSource,
	}}
	n.hook = func() {
		p.p.Grant.ExcludedPaths = append(p.p.Grant.ExcludedPaths, authority.Exclusion{
			WorkspaceID:       "work",
			Path:              "/work/private",
			RestrictionSource: authority.OwnerRestrictionSource,
		})
	}
	result, err := s.ListEntries(context.Background(), listRequest(request))
	if result != nil || n.lists != 1 {
		t.Fatal("disclosed or repeated listing")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "owner-restriction")
}

func TestExactReadNeverGrantsDirectoryListing(t *testing.T) {
	s, p, _, n, _, r := fixture(t)
	p.p.Grant.Workspaces[0].Mode = authority.Exact
	p.p.Grant.Workspaces[0].Paths = []string{"/work/readme"}
	if _, err := s.ReadFile(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if n.readRequest.Workspace.ExactFilePaths == nil || len(n.readRequest.Workspace.ExactFilePaths) != 1 || n.readRequest.Workspace.ExactFilePaths[0] != "readme" {
		t.Fatal("lost exact allowlist")
	}
	result, err := s.ListEntries(context.Background(), listRequest(r))
	if result != nil {
		t.Fatal("disclosed list")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "task-grant")
	if n.lists != 0 {
		t.Fatal("reached native list")
	}
	r.RelativePath = "other"
	res, err := s.ReadFile(context.Background(), r)
	if res != nil {
		t.Fatal("disclosed related file")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "task-grant")
}

func TestReadRefusesBeforeNative(t *testing.T) {
	tests := []struct {
		name   string
		code   string
		source string
		change func(*authorities, *approvals, *ReadFileQuery, *authority.Binding)
	}{
		{"owner", "AUTHORITY_OWNER_MISMATCH", "task-grant", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) { b.OwnerID = "other" }},
		{"session", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) { b.SessionID = "other" }},
		{"epoch", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) { b.TaskEpoch++ }},
		{"missing grant", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) { p.p = nil }},
		{"authority store", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) {
			p.err = errors.New("private store detail")
		}},
		{"missing approval", "COMPUTER_APPROVAL_NOT_FOUND", "computer-policy", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) { a.a = nil }},
		{"approval store", "COMPUTER_APPROVAL_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) {
			a.err = errors.New("private store detail")
		}},
		{"missing workspace", "AUTHORITY_PATH_DENIED", "task-grant", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) { r.WorkspaceID = "missing" }},
		{"revoked capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) { a.a.Capabilities = nil }},
		{"stale generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) { a.a.Generation++ }},
		{"denied alias", "AUTHORITY_PATH_DENIED", "owner-restriction", func(p *authorities, a *approvals, r *ReadFileQuery, b *authority.Binding) {
			p.p.Grant.ExcludedPaths = []authority.Exclusion{{
				WorkspaceID:       "work",
				Path:              "/work/Café",
				RestrictionSource: authority.OwnerRestrictionSource,
			}}
			r.RelativePath = "CAFE/secret"
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, _, r := fixture(t)
			test.change(p, a, &r, &s.Access.(*selectedAccess).binding)
			result, err := s.ReadFile(context.Background(), r)
			if result != nil || n.reads != 0 {
				t.Fatal("disclosed/reached native")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
	for _, path := range []string{"", "/absolute", "../escape", "a/../b", "a//b", "a/./b", "a/", "a\\b", "a\x00b", "a\nb", "a\x7fb", string([]byte{0xff})} {
		t.Run(path, func(t *testing.T) {
			s, _, _, n, _, r := fixture(t)
			r.RelativePath = path
			result, err := s.ReadFile(context.Background(), r)
			if result != nil || n.reads != 0 {
				t.Fatal("disclosed/reached native")
			}
			expectFailure(t, err, "COMPUTER_PATH_INVALID", "task-grant")
		})
	}
}

func TestNoDisclosureAfterNativeYield(t *testing.T) {
	tests := []struct {
		name   string
		code   string
		source string
		change func(*authorities, *approvals, *testClock, context.CancelFunc)
	}{
		{"missing grant", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) { p.p = nil }},
		{"authority unavailable", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			p.err = errors.New("private")
		}},
		{"missing approval", "COMPUTER_APPROVAL_NOT_FOUND", "computer-policy", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) { a.a = nil }},
		{"approval unavailable", "COMPUTER_APPROVAL_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			a.err = errors.New("private")
		}},
		{"identity changed", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			p.p.Grant.TaskID = "other"
		}},
		{"scope changed", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			p.p.Grant.Workspaces[0].Mode = authority.Exact
			p.p.Grant.Workspaces[0].Paths = []string{"/work/readme"}
		}},
		{"root inode changed", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			a.a.Workspaces[0].RootIdentity.Inode = "other"
		}},
		{"root device changed", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			a.a.Workspaces[0].RootIdentity.Device = "other"
		}},
		{"approved root changed", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			a.a.Workspaces[0].Root = "/"
		}},
		{"capability revoked", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) { a.a.Capabilities = nil }},
		{"grant capability revoked", "AUTHORITY_CAPABILITY_DENIED", "task-grant", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			p.p.Grant.Capabilities = nil
		}},
		{"generation changed", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) { a.a.Generation++ }},
		{"grant replaced", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			p.p.Grant.AuthorityID = "new-grant"
		}},
		{"expired", "AUTHORITY_EXPIRED", "task-grant", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) {
			c.now = c.now.Add(2 * time.Minute)
		}},
		{"cancelled", "WORKSPACE_REQUEST_CANCELLED", "native-workspace", func(p *authorities, a *approvals, c *testClock, cancel context.CancelFunc) { cancel() }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, c, r := fixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			n.hook = func() { test.change(p, a, c, cancel) }
			result, err := s.ReadFile(ctx, r)
			if result != nil || n.reads != 1 {
				t.Fatal("disclosed/retried")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
}

func TestCancellationDuringFinalLookup(t *testing.T) {
	s, _, a, n, _, r := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	a.hook = func() {
		calls++
		if calls == 2 {
			cancel()
		}
	}
	result, err := s.ReadFile(ctx, r)
	if result != nil || n.reads != 1 {
		t.Fatal("disclosed/retried")
	}
	expectFailure(t, err, "WORKSPACE_REQUEST_CANCELLED", "native-workspace")
}

func TestRevocationAtFinalSnapshotAdmissionCannotDisclose(t *testing.T) {
	for _, list := range []bool{false, true} {
		s, p, a, n, _, request := fixture(t)
		calls := 0
		a.hook = func() {
			calls++
			if calls == 2 {
				p.p = nil
			}
		}
		var err error
		if list {
			out, e := s.ListEntries(context.Background(), listRequest(request))
			err = e
			if out != nil {
				t.Fatal("revoked listing disclosed")
			}
		} else {
			out, e := s.ReadFile(context.Background(), request)
			err = e
			if out != nil {
				t.Fatal("revoked bytes disclosed")
			}
		}
		expectFailure(t, err, "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store")
		if n.reads+n.lists != 1 {
			t.Fatal("native operation retried")
		}
	}
}

type fixtureService struct {
	*Service
	*workspacefixture.Route
	selected authority.Binding
}

func fixed(native clientport.Workspace, now clock.Clock, access capabilityport.ExecutionAccessRepository) fixtureService {
	route := &workspacefixture.Route{
		Files:  native,
		Access: access,
	}
	return fixtureService{
		Service: New(Deps{
			Clock: now,
			Route: selectedStub(route.Current),
		}),
		Route:    route,
		selected: access.Binding(),
	}
}

func expectAdmission(t *testing.T, err error, code, source string) {
	t.Helper()
	var decided *domain.WorkspaceFailure
	if !errors.As(err, &decided) || decided.Code != code || decided.Source != source || decided.Retry != "never" {
		t.Fatalf("got %v, want %s from %s without a retry", err, code, source)
	}
}

// observed records the selection before any file client can run.
type observed struct {
	*workspacefixture.Route
	expected   authority.Binding
	kinds      []authority.Capability
	catalogues int
	refusal    error
	after      func()
}

func (r *observed) Native() clientport.Workspace {
	if r.refusal != nil {
		panic("refused lease reached the file client")
	}
	return r.Files
}

func (r *observed) Select(_ context.Context, params capabilityport.ReadRouteSelectParams) (capabilityport.ExecutionAccessRepository, error) {
	expected := params.Expected
	kind := params.Kind

	r.expected = expected
	r.kinds = append(r.kinds, kind)
	if r.after != nil {
		r.after()
	}
	if r.refusal != nil {
		return nil, r.refusal
	}
	return r.Access, nil
}

func (r *observed) SelectCatalogue(_ context.Context, expected authority.Binding) (capabilityport.ExecutionAccessRepository, error) {
	r.expected = expected
	r.catalogues++
	if r.after != nil {
		r.after()
	}
	if r.refusal != nil {
		return nil, r.refusal
	}
	return r.Access, nil
}

func TestEachCallSelectsOnceAndStopsAtARefusal(t *testing.T) {
	base, _, _, _, now, q := fixture(t)
	q.Expected = base.selected
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		kind authority.Capability
		run  func(*Service) error
	}{
		{"read", authority.Read, func(s *Service) error { _, err := s.ReadFile(ctx, q); return err }},
		{"diagnostic", authority.Read, func(s *Service) error {
			_, err := s.AuthorizeReadDiagnostic(ctx, AuthorizeReadDiagnosticQuery(q))
			return err
		}},
		{"list", authority.List, func(s *Service) error {
			_, err := s.ListEntries(ctx, ListEntriesQuery{Expected: q.Expected})
			return err
		}},
		{"search", authority.Search, func(s *Service) error {
			_, err := s.SearchFiles(ctx, SearchFilesQuery{Expected: q.Expected})
			return err
		}},
		{"bootstrap", authority.Read, func(s *Service) error {
			_, err := s.BootstrapWorkspace(ctx, BootstrapWorkspaceQuery{Expected: q.Expected})
			return err
		}},
		{"catalogue", "", func(s *Service) error {
			_, err := s.ListWorkspaces(ctx, ListWorkspacesQuery{Expected: q.Expected})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := &observed{
				Route: &workspacefixture.Route{
					Files:  files.Unasked{},
					Access: base.Access,
				},
				refusal: authority.Fail("AUTHORITY_EXPIRED", "task-grant"),
			}
			calls := 0
			service := New(Deps{
				Clock: now,
				Route: selectedStub(func() (capabilityport.ReadRoute, error) { calls++; return route, nil }),
			})
			err := tc.run(service)
			expectAdmission(t, err, "AUTHORITY_EXPIRED", "task-grant")
			if calls != 1 || route.expected != q.Expected || len(route.kinds)+route.catalogues != 1 {
				t.Fatal("wrong number of attempts or caller", calls, route)
			}
			if tc.name == "catalogue" {
				if route.catalogues != 1 {
					t.Fatal("catalogue asked for an ordinary lease")
				}
			} else if len(route.kinds) != 1 || route.kinds[0] != tc.kind {
				t.Fatal("wrong lease", route.kinds)
			}
		})
	}
}

func TestReadUsesTheReplacementRouteAndItsFileClient(t *testing.T) {
	first, _, _, a, now, q := fixture(t)
	second, _, _, b, _, _ := fixture(t)
	q.Expected = first.selected
	active := first.Route
	service := New(Deps{
		Clock: now,
		Route: selectedStub(func() (capabilityport.ReadRoute, error) { return active, nil }),
	})
	for _, next := range []*workspacefixture.Route{first.Route, second.Route} {
		active = next
		if out, err := service.ReadFile(context.Background(), q); err != nil || out == nil {
			t.Fatal(out, err)
		}
	}
	if a.reads != 1 || b.reads != 1 {
		t.Fatal("wrong file client", a.reads, b.reads)
	}
}

func TestDiscoveryChecksTheCallerAfterSelection(t *testing.T) {
	base, _, _, native, now, _ := discoveryFixture(t)
	for _, bootstrap := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		route := &observed{
			Route: base.Route,
			after: cancel,
		}
		service := New(Deps{
			Clock: now,
			Route: selectedStub(func() (capabilityport.ReadRoute, error) { return route, nil }),
		})
		var err error
		if bootstrap {
			_, err = service.BootstrapWorkspace(ctx, bootstrapRequest("."))
		} else {
			_, err = service.ListWorkspaces(ctx, ListWorkspacesQuery{})
		}
		cancel()
		expectAdmission(t, err, "WORKSPACE_REQUEST_CANCELLED", "transport")
		if len(native.lists)+len(native.reads) != 0 || len(route.kinds)+route.catalogues != 1 {
			t.Fatal("cancelled admission reached files or repeated")
		}
	}
}

func TestCancellationBeforeSelectionDoesNotAskForARoute(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	service := New(Deps{Route: selectedStub(func() (capabilityport.ReadRoute, error) {
		t.Fatal("called after cancellation")
		return nil, nil
	})})
	_, err := service.ReadFile(ctx, ReadFileQuery{})
	expectFailure(t, err, "WORKSPACE_REQUEST_CANCELLED", "native-workspace")
}

func TestRefusalDoesNotRetainTheRoute(t *testing.T) {
	base, _, _, n, c, q := fixture(t)
	q.Expected = base.selected
	refused := &observed{
		Route:   base.Route,
		refusal: authority.Fail("AUTHORITY_EXPIRED", "task-grant"),
	}
	var current capabilityport.ReadRoute = refused
	service := New(Deps{
		Clock: c,
		Route: selectedStub(func() (capabilityport.ReadRoute, error) { return current, nil }),
	})
	_, err := service.ReadFile(context.Background(), q)
	expectAdmission(t, err, "AUTHORITY_EXPIRED", "task-grant")
	if n.reads != 0 || len(refused.kinds) != 1 {
		t.Fatal("retried or disclosed the refusal")
	}
	current = base.Route
	if out, err := service.ReadFile(context.Background(), q); err != nil || out == nil || n.reads != 1 || len(refused.kinds) != 1 {
		t.Fatal(out, err, n.reads)
	}
}

func TestReadDiagnosticRechecksAuthorityBeforeDisclosure(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		s, _, approval, n, _, r := fixture(t)
		n.err = &domain.AuthorityFailure{
			Code:   "WORKSPACE_PATH_REFUSED",
			Source: "native-workspace",
			Retry:  "never",
			Stage:  "target",
			Reason: "link_not_supported",
		}
		if revoked {
			n.hook = func() { approval.a.Capabilities = nil }
		}
		out, err := s.ReadFile(context.Background(), r)
		if out != nil || n.reads != 1 {
			t.Fatal("unexpected disclosure or repeated read")
		}
		if revoked {
			expectFailure(t, err, "AUTHORITY_CAPABILITY_DENIED", "computer-policy")
			var failure *domain.AuthorityFailure
			if !errors.As(err, &failure) || failure.Stage != "" || failure.Reason != "" {
				t.Fatalf("revoked diagnostic leaked: %v", err)
			}
		} else {
			var failure *domain.AuthorityFailure
			if !errors.As(err, &failure) || failure.Code != "WORKSPACE_PATH_REFUSED" || failure.Stage != "target" || failure.Reason != "link_not_supported" {
				t.Fatalf("diagnostic lost: %v", err)
			}
		}
	}
}

func TestReadDiagnosticBindingFailurePreservesOriginalRefusal(t *testing.T) {
	s, _, _, n, _, request := fixture(t)
	n.err = &domain.AuthorityFailure{
		Code:   "WORKSPACE_PATH_REFUSED",
		Source: "native-workspace",
		Retry:  "never",
		Stage:  "target",
		Reason: "link_not_supported",
	}
	n.bindErr = errors.New("private binding failure")
	result, err := s.ReadFile(context.Background(), request)
	var failure *domain.AuthorityFailure
	if result != nil || !errors.As(err, &failure) || failure.Code != "WORKSPACE_PATH_REFUSED" || failure.Retry != "never" || failure.Stage != "" || failure.Reason != "" || failure.DiagnosticBinding != "" {
		t.Fatalf("original refusal changed or unbound detail leaked: %+v", failure)
	}
}

func TestReadBuildsNativeAuthorityAndIndependentResponse(t *testing.T) {
	s, p, a, n, _, r := fixture(t)
	p.p.Grant.Workspaces[0].Root = "/work/src"
	p.p.Grant.ExcludedPaths = []authority.Exclusion{{
		WorkspaceID:       "work",
		Path:              "/work/src/private",
		RestrictionSource: authority.OwnerRestrictionSource,
	}}
	a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/src/cache"}}
	r.RelativePath = "readme"
	r.Range = &workspace.Range{
		Offset: 2,
		Length: 4,
	}
	next := uint64(6)
	n.read = &clientport.ReadResult{
		Text:  "text",
		Bytes: 4,
		Page: &workspace.Page{
			Offset:     2,
			Size:       8,
			NextOffset: &next,
		},
	}
	ctx := context.Background()
	result, err := s.ReadFile(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	d := n.readRequest.Workspace
	if d.Root != "/work/src" || d.ApprovedRoot.Path != "/work" || d.ApprovedRoot.Device != "1" || d.ApprovedRoot.Inode != "2" || d.ExactFilePaths != nil || len(d.DeniedPaths) != 2 {
		t.Fatalf("wrong descriptor: %#v", d)
	}
	if n.ctx != ctx || n.reads != 1 || result.Page.NextOffset == n.read.Page.NextOffset {
		t.Fatal("lost context or aliased response")
	}
	if n.readRequest.Range.Offset != 2 || n.readRequest.Range.Length != 4 {
		t.Fatal("lost byte range")
	}
}

func TestNativeRefusalsRemainOneShot(t *testing.T) {
	for _, nativeErr := range []error{authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace"), errors.New("private path/helper diagnostics")} {
		s, _, _, n, _, r := fixture(t)
		n.err = nativeErr
		result, err := s.ReadFile(context.Background(), r)
		if result != nil || n.reads != 1 {
			t.Fatal("disclosed/retried")
		}
		code := "WORKSPACE_HELPER_FAILED"
		if _, ok := nativeErr.(*domain.AuthorityFailure); ok {
			code = "WORKSPACE_ROOT_CHANGED"
		}
		expectFailure(t, err, code, "native-workspace")
	}
	s, _, _, n, _, r := fixture(t)
	n.read = nil
	result, err := s.ReadFile(context.Background(), r)
	if result != nil {
		t.Fatal("nil success")
	}
	expectFailure(t, err, "WORKSPACE_HELPER_FAILED", "native-workspace")
}

type selectedStub func() (capabilityport.ReadRoute, error)

func (f selectedStub) Selected() (capabilityport.ReadRoute, error) {
	return f()
}

func TestFixed(t *testing.T) {
	r := &struct {
		capabilityport.ReadRoute
	}{}
	got, err := (Fixed{Route: r}).Selected()
	if err != nil || got != r {
		t.Fatal(got, err)
	}
}
