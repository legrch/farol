package approval

import (
	"reflect"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestProjectKeepsOrderAbsentGitAndExclusions(t *testing.T) {
	expires := time.Unix(1900000000, 7)
	plain := authority.ApprovedWorkspace{WorkspaceID: "plain", Root: "/plain", Access: authority.ReadAccess, ShellVerified: true}
	got := Project(authority.Approval{Generation: 9, ExpiresAt: expires,
		Workspaces:    []authority.ApprovedWorkspace{plain, {WorkspaceID: "git", Root: "/git", Access: authority.WriteAccess, GitMetadata: &authority.GitMetadata{GitDirectory: "/git/.git", CommonDirectory: "/common"}, GitHistoryApproved: true}, plain},
		ExcludedPaths: []authority.Exclusion{{WorkspaceID: "git", Path: "a"}, {WorkspaceID: "plain", Path: "b"}, {WorkspaceID: "git", Path: "c"}}})
	ungit := Workspace{WorkspaceID: "plain", Root: "/plain", Access: "read"}
	want := Response{Generation: 9, ExpiresAt: expires,
		Workspaces: []Workspace{ungit, {WorkspaceID: "git", Root: "/git", Access: "write", GitCommonDirectory: "/common", HistoryApproved: true}, ungit},
		Excluded:   []string{"git", "plain", "git"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("projection %+v", got)
	}
	if empty := Project(authority.Approval{}); !reflect.DeepEqual(empty, Response{}) {
		t.Fatalf("empty approval %+v", empty)
	}
}

func TestProjectionSharesNothingWithTheSavedApproval(t *testing.T) {
	saved := authority.Approval{
		Workspaces:    []authority.ApprovedWorkspace{{WorkspaceID: "git", Root: "/git", GitMetadata: &authority.GitMetadata{CommonDirectory: "/common"}}},
		ExcludedPaths: []authority.Exclusion{{WorkspaceID: "git", Path: "a"}},
	}
	got := Project(saved)
	saved.Workspaces[0].Root, saved.Workspaces[0].GitMetadata.CommonDirectory, saved.ExcludedPaths[0].WorkspaceID = "/changed", "/changed", "changed"
	if got.Workspaces[0].Root != "/git" || got.Workspaces[0].GitCommonDirectory != "/common" || got.Excluded[0] != "git" {
		t.Fatalf("projection follows the saved approval %+v", got)
	}
	got.Workspaces[0].WorkspaceID, got.Excluded[0] = "caller", "caller"
	if saved.Workspaces[0].WorkspaceID != "git" || saved.ExcludedPaths[0].WorkspaceID != "changed" {
		t.Fatalf("saved approval follows the caller %+v", saved)
	}
}
