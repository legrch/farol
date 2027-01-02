package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func TestCompareEqualStatesIsUnchanged(t *testing.T) {
	needs := "a"
	state := State{
		Revision: 1,
		Step: snapshot.Readiness{
			NeedsAction: &needs,
			Verified:    &snapshot.Verification{WorkspaceID: new("work")},
		},
	}
	same := state
	same.Step.NeedsAction = new("a")
	same.Step.Verified = &snapshot.Verification{WorkspaceID: new("work")}
	if d := compare(state, same); d.Step != (Step{}) || d.Revision != nil || d.Folders != nil {
		t.Fatalf("equal values reported as changed: %+v", d)
	}
}

func TestCompareTellsClearedFromUnchanged(t *testing.T) {
	before := State{Step: snapshot.Readiness{
		Unavailable: new("gone"),
		Verified:    &snapshot.Verification{WorkspaceID: new("work")},
	}}
	after := State{Step: snapshot.Readiness{Verified: &snapshot.Verification{WorkspaceID: new("other")}}}
	d := compare(before, after)
	if d.Step.Unavailable == nil || d.Step.Unavailable.Value != nil || d.Step.NeedsAction != nil {
		t.Fatalf("cleared field: %+v", d.Step)
	}
	if d.Step.Verified == nil || *d.Step.Verified.Value.WorkspaceID != "other" {
		t.Fatal("another verified folder was not reported")
	}
}

func TestCompareReportsAStatedNo(t *testing.T) {
	folder := snapshot.Workspace{WorkspaceID: "work"}
	refused := folder
	refused.GitHistoryApproved = new(false)
	d := compare(State{Computer: snapshot.Computer{Workspaces: []snapshot.Workspace{folder}}}, State{Computer: snapshot.Computer{Workspaces: []snapshot.Workspace{refused}}})
	if len(d.Folders) != 1 || d.Folders[0].GitHistoryApproved == nil || *d.Folders[0].GitHistoryApproved {
		t.Fatalf("stated refusal lost: %+v", d.Folders)
	}
}
