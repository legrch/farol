package approval

import (
	"reflect"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/domain/authority"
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
