package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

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
		change             func(*authorities, *approvals, *ReadQuery)
	}{
		{"owner", "AUTHORITY_OWNER_MISMATCH", "task-grant", func(p *authorities, a *approvals, r *ReadQuery) { r.OwnerID = "other" }},
		{"session", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *authorities, a *approvals, r *ReadQuery) { r.SessionID = "other" }},
		{"epoch", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *authorities, a *approvals, r *ReadQuery) { r.TaskEpoch++ }},
		{"missing grant", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, a *approvals, r *ReadQuery) { p.p = nil }},
		{"authority store", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, r *ReadQuery) { p.err = errors.New("private store detail") }},
		{"missing approval", "COMPUTER_APPROVAL_NOT_FOUND", "computer-policy", func(p *authorities, a *approvals, r *ReadQuery) { a.a = nil }},
		{"approval store", "COMPUTER_APPROVAL_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, r *ReadQuery) { a.err = errors.New("private store detail") }},
		{"missing workspace", "AUTHORITY_PATH_DENIED", "task-grant", func(p *authorities, a *approvals, r *ReadQuery) { r.WorkspaceID = "missing" }},
		{"revoked capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(p *authorities, a *approvals, r *ReadQuery) { a.a.Capabilities = nil }},
		{"stale generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *authorities, a *approvals, r *ReadQuery) { a.a.Generation++ }},
		{"denied alias", "AUTHORITY_PATH_DENIED", "owner-restriction", func(p *authorities, a *approvals, r *ReadQuery) {
			p.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/Café", RestrictionSource: authority.OwnerRestrictionSource}}
			r.RelativePath = "CAFE/secret"
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, _, r := fixture(t)
			test.change(p, a, &r)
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
		change             func(*authorities, *approvals, *clock, context.CancelFunc)
	}{
		{"missing grant", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { p.p = nil }},
		{"authority unavailable", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { p.err = errors.New("private") }},
		{"missing approval", "COMPUTER_APPROVAL_NOT_FOUND", "computer-policy", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { a.a = nil }},
		{"approval unavailable", "COMPUTER_APPROVAL_STORE_UNAVAILABLE", "authority-store", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { a.err = errors.New("private") }},
		{"identity changed", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { p.p.Grant.TaskID = "other" }},
		{"scope changed", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) {
			p.p.Grant.Workspaces[0].Mode = authority.Exact
			p.p.Grant.Workspaces[0].Paths = []string{"/work/readme"}
		}},
		{"root inode changed", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) {
			a.a.Workspaces[0].RootIdentity.Inode = "other"
		}},
		{"root device changed", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) {
			a.a.Workspaces[0].RootIdentity.Device = "other"
		}},
		{"approved root changed", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { a.a.Workspaces[0].Root = "/" }},
		{"capability revoked", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { a.a.Capabilities = nil }},
		{"grant capability revoked", "AUTHORITY_CAPABILITY_DENIED", "task-grant", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { p.p.Grant.Capabilities = nil }},
		{"generation changed", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { a.a.Generation++ }},
		{"grant replaced", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) {
			p.p.Grant.AuthorityID = "new-grant"
		}},
		{"expired", "AUTHORITY_EXPIRED", "task-grant", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) {
			c.now = c.now.Add(2 * time.Minute)
		}},
		{"cancelled", "WORKSPACE_REQUEST_CANCELLED", "native-workspace", func(p *authorities, a *approvals, c *clock, cancel context.CancelFunc) { cancel() }},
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
