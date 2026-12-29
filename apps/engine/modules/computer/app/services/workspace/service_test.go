package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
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

func (store access) WithSnapshot(ctx context.Context, id string, inspect func(port.AccessSnapshot) error) error {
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
	return inspect(port.AccessSnapshot{Participant: store.p.p, Approval: store.a.a})
}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

type native struct {
	files.Unasked
	reads, lists int
	readRequest  storeport.ReadRequest
	listRequest  storeport.ListRequest
	hook         func()
	err          error
	bindErr      error
	read         *storeport.ReadResponse
	list         *storeport.ListResponse
	ctx          context.Context
}

func (n *native) Read(ctx context.Context, r storeport.ReadRequest) (*storeport.ReadResponse, error) {
	n.reads++
	n.readRequest = r
	n.ctx = ctx
	if n.hook != nil {
		n.hook()
	}
	return n.read, n.err
}

func (n *native) AuthorizeReadDiagnostic(context.Context, storeport.ReadRequest) error { return nil }

func (n *native) BindReadDiagnostic(_ storeport.ReadRequest, value storeport.ReadDiagnosticSnapshot) (string, error) {
	if n.bindErr != nil {
		return "", n.bindErr
	}
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%#v", value))), nil
}

func (n *native) List(ctx context.Context, r storeport.ListRequest) (*storeport.ListResponse, error) {
	n.lists++
	n.listRequest = r
	n.ctx = ctx
	if n.hook != nil {
		n.hook()
	}
	return n.list, n.err
}

func fixture(t *testing.T) (*Service, *authorities, *approvals, *native, *clock, ReadQuery) {
	t.Helper()
	c := &clock{now: time.Unix(1000, 0)}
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
	n := &native{read: &storeport.ReadResponse{Text: "private text", Bytes: 12, SHA256: "digest"}, list: &storeport.ListResponse{Entries: []string{"readme"}}}
	r := ReadQuery{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 4, ParticipantID: "critic", TurnID: "turn", Generation: 5, CallID: "call", WorkspaceID: "work", RelativePath: "readme"}
	return New(access{p: repo, a: a}, n, c), repo, a, n, c, r
}

func expectFailure(t *testing.T, err error, code, source string) {
	t.Helper()
	var f *authority.Failure
	if !errors.As(err, &f) || f.Code != code || f.Source != source || f.Retry != "never" {
		t.Fatalf("got %v, want %s from %s", err, code, source)
	}
}

type unbound struct{ *native }

func (unbound) BindReadDiagnostic(storeport.ReadRequest, storeport.ReadDiagnosticSnapshot) (string, error) {
	return "not-a-digest", nil
}

// diagnostic is the binding AuthorizeReadDiagnostic disclosed, empty when it
// disclosed nothing.
func diagnostic(s *Service, r ReadQuery) (string, error) {
	out, err := s.AuthorizeReadDiagnostic(context.Background(), AuthorizeReadDiagnosticQuery(r))
	if out == nil {
		return "", err
	}
	return out.Binding, err
}

func listRequest(r ReadQuery) ListQuery {
	return ListQuery{OwnerID: r.OwnerID, SessionID: r.SessionID, TaskID: r.TaskID, TaskEpoch: r.TaskEpoch, ParticipantID: r.ParticipantID, TurnID: r.TurnID, Generation: r.Generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativePath: "."}
}
