package claude

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestRuntime(t *testing.T) {
	r := Runtime{
		Generation: 1,
		Wanted:     true,
		Approval: authority.Approval{
			Generation: 4,
			Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "a"}},
			Network:    authority.NoNetwork,
			Commands:   authority.NoCommands,
		},
	}
	next := r
	next.Generation++
	if r.Same(next) {
		t.Fatal("a new saved choice reused a session")
	}
	next = r
	next.Approval.ExpiresAt = next.Approval.ExpiresAt.Add(time.Hour)
	if !r.Same(next) {
		t.Fatal("renewal reopened the session")
	}
	next.Publication.Fence = "2"
	if r.Same(next) {
		t.Fatal("another publication reused a session")
	}
	next = r
	next.Approval.Generation++
	if r.Same(next) {
		t.Fatal("reused a superseded computer")
	}
	next.Approval.Network = authority.ApprovedNetwork
	if next.Enabled() {
		t.Fatal("accepted network access")
	}
	next = r
	next.Approval.Commands = authority.FullCommands
	if next.Enabled() {
		t.Fatal("accepted unrestricted commands")
	}
	next = r
	next.Approval.Workspaces = nil
	if next.Enabled() {
		t.Fatal("started without folders")
	}
}

func TestSupersedesFailure(t *testing.T) {
	failed := Runtime{
		Generation: 2,
		Wanted:     true,
		Approval: authority.Approval{
			Generation: 3,
			Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "a"}},
			Network:    authority.NoNetwork,
			Commands:   authority.NoCommands,
		},
	}
	for _, row := range []struct {
		name   string
		change func(*Runtime)
		want   bool
	}{
		{"same", func(*Runtime) {}, false},
		{"off", func(r *Runtime) { r.Wanted = false }, true},
		{"unread", func(r *Runtime) { *r = Runtime{} }, false},
		{"pause", func(r *Runtime) { r.Approval = authority.Approval{} }, false},
		{"receipt", func(r *Runtime) { r.Publication.Fence = "2" }, false},
		{"generation during pause", func(r *Runtime) { r.Generation++; r.Approval = authority.Approval{} }, true},
		{"policy", func(r *Runtime) { r.Approval.Commands = authority.WorkspaceCommands }, true},
	} {
		next := failed
		row.change(&next)
		if next.SupersedesFailure(failed) != row.want {
			t.Error(row.name)
		}
	}
}
