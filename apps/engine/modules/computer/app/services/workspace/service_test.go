package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/tests/support/files"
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

func (store access) WithSnapshot(ctx context.Context, id string, inspect func(authority.Snapshot) error) error {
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
	return inspect(authority.Snapshot{Participant: store.p.p, Approval: store.a.a})
}

type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

type native struct {
	files.Unasked
	reads, lists int
	readRequest  client.ReadRequest
	listRequest  client.ListRequest
	hook         func()
	err          error
	bindErr      error
	read         *client.ReadResponse
	list         *client.ListResponse
	ctx          context.Context
}

func (n *native) Read(ctx context.Context, r client.ReadRequest) (*client.ReadResponse, error) {
	n.reads++
	n.readRequest = r
	n.ctx = ctx
	if n.hook != nil {
		n.hook()
	}
	return n.read, n.err
}

func (n *native) AuthorizeReadDiagnostic(context.Context, client.ReadRequest) error { return nil }

func (n *native) BindReadDiagnostic(_ client.ReadRequest, value client.ReadDiagnosticSnapshot) (string, error) {
	if n.bindErr != nil {
		return "", n.bindErr
	}
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%#v", value))), nil
}

func (n *native) List(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
	n.lists++
	n.listRequest = r
	n.ctx = ctx
	if n.hook != nil {
		n.hook()
	}
	return n.list, n.err
}

func fixture(t *testing.T) (leased, *authorities, *approvals, *native, *testClock, ReadQuery) {
	t.Helper()
	c := &testClock{now: time.Unix(1000, 0)}
	a := &approvals{a: &authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.Read, authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: c.now.Add(time.Hour)}}
	g, err := authority.Derive(*a.a, authority.Admission{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 4}, AuthorityID: "grant", ComputerID: "computer", ComputerGeneration: 3, Policy: authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/work", Mode: authority.Subtree, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Read, authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: c.now.Add(time.Minute)}}, c.now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := authority.Create(*g, authority.ParticipantAdmission{ParticipantID: "critic", Role: authority.Critic, MutationOwnership: authority.NoOwnership})
	if err != nil {
		t.Fatal(err)
	}
	repo := &authorities{p: p}
	n := &native{read: &client.ReadResponse{Text: "private text", Bytes: 12, SHA256: "digest"}, list: &client.ListResponse{Entries: []string{"readme"}}}
	binding := authority.Binding{Identity: p.Grant.Identity, ParticipantID: "critic", TurnID: "turn"}
	s, err := For(New(Deps{Workspace: n, Clock: c}), selectedAccess{access: access{p: repo, a: a}, binding: binding})
	if err != nil {
		t.Fatal(err)
	}
	return s, repo, a, n, c, ReadQuery{WorkspaceID: "work", RelativePath: "readme"}
}

func expectFailure(t *testing.T, err error, code, source string) {
	t.Helper()
	var f *domain.AuthorityFailure
	if !errors.As(err, &f) || f.Code != code || f.Source != source || f.Retry != "never" {
		t.Fatalf("got %v, want %s from %s", err, code, source)
	}
}

type unbound struct{ *native }

func (unbound) BindReadDiagnostic(client.ReadRequest, client.ReadDiagnosticSnapshot) (string, error) {
	return "not-a-digest", nil
}

// diagnostic is the binding AuthorizeReadDiagnostic disclosed, empty when it
// disclosed nothing.
func diagnostic(s leased, r ReadQuery) (string, error) {
	out, err := s.AuthorizeReadDiagnostic(context.Background(), AuthorizeReadDiagnosticQuery(r))
	if out == nil {
		return "", err
	}
	return out.Binding, err
}

func listRequest(r ReadQuery) ListQuery {
	return ListQuery{WorkspaceID: r.WorkspaceID, RelativePath: "."}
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
	p.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/cache", RestrictionSource: authority.ComputerApprovalSource}}
	n.hook = func() {
		p.p.Grant.ExcludedPaths = append(p.p.Grant.ExcludedPaths, authority.Exclusion{WorkspaceID: "work", Path: "/work/private", RestrictionSource: authority.OwnerRestrictionSource})
	}
	result, err := s.List(context.Background(), listRequest(request))
	if result != nil || n.lists != 1 {
		t.Fatal("disclosed or repeated listing")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "owner-restriction")
}

func TestExactReadNeverGrantsDirectoryListing(t *testing.T) {
	s, p, _, n, _, r := fixture(t)
	p.p.Grant.Workspaces[0].Mode = authority.Exact
	p.p.Grant.Workspaces[0].Paths = []string{"/work/readme"}
	if _, err := s.Read(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if n.readRequest.Workspace.ExactFilePaths == nil || len(n.readRequest.Workspace.ExactFilePaths) != 1 || n.readRequest.Workspace.ExactFilePaths[0] != "readme" {
		t.Fatal("lost exact allowlist")
	}
	result, err := s.List(context.Background(), listRequest(r))
	if result != nil {
		t.Fatal("disclosed list")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "task-grant")
	if n.lists != 0 {
		t.Fatal("reached native list")
	}
	r.RelativePath = "other"
	res, err := s.Read(context.Background(), r)
	if res != nil {
		t.Fatal("disclosed related file")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "task-grant")
}

func TestReadRefusesBeforeNative(t *testing.T) {
	tests := []struct {
		name, code, source string
		change             func(*authorities, *approvals, *ReadQuery, *authority.Binding)
	}{
		{"owner", "AUTHORITY_OWNER_MISMATCH", "task-grant", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) { b.OwnerID = "other" }},
		{"session", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) { b.SessionID = "other" }},
		{"epoch", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) { b.TaskEpoch++ }},
		{"missing grant", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) { p.p = nil }},
		{"authority store", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) {
			p.err = errors.New("private store detail")
		}},
		{"missing approval", "COMPUTER_APPROVAL_NOT_FOUND", "computer-policy", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) { a.a = nil }},
		{"approval store", "COMPUTER_APPROVAL_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) {
			a.err = errors.New("private store detail")
		}},
		{"missing workspace", "AUTHORITY_PATH_DENIED", "task-grant", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) { r.WorkspaceID = "missing" }},
		{"revoked capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) { a.a.Capabilities = nil }},
		{"stale generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) { a.a.Generation++ }},
		{"denied alias", "AUTHORITY_PATH_DENIED", "owner-restriction", func(p *authorities, a *approvals, r *ReadQuery, b *authority.Binding) {
			p.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/Café", RestrictionSource: authority.OwnerRestrictionSource}}
			r.RelativePath = "CAFE/secret"
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, _, r := fixture(t)
			test.change(p, a, &r, &s.selected)
			result, err := s.Read(context.Background(), r)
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
			result, err := s.Read(context.Background(), r)
			if result != nil || n.reads != 0 {
				t.Fatal("disclosed/reached native")
			}
			expectFailure(t, err, "COMPUTER_PATH_INVALID", "task-grant")
		})
	}
}

func TestNoDisclosureAfterNativeYield(t *testing.T) {
	tests := []struct {
		name, code, source string
		change             func(*authorities, *approvals, *testClock, context.CancelFunc)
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
			result, err := s.Read(ctx, r)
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
	result, err := s.Read(ctx, r)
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
			out, e := s.List(context.Background(), listRequest(request))
			err = e
			if out != nil {
				t.Fatal("revoked listing disclosed")
			}
		} else {
			out, e := s.Read(context.Background(), request)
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
