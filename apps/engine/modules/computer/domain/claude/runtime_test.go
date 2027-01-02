package claude

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestRuntime(t *testing.T) {
	r := Runtime{
		Generation: 1,
		Approval: authority.Approval{
			Generation: 4,
			Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "a"}},
			Network:    authority.NoNetwork,
			Commands:   authority.NoCommands,
		},
	}
	next := r
	next.Generation++
	if !r.Same(next) {
		t.Fatal("unchanged access reopened a session")
	}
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
