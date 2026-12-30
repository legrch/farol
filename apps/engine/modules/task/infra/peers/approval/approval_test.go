package approval

import (
	"context"
	"reflect"
	"testing"
	"time"

	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestGrantMapsEveryValueInOrder(t *testing.T) {
	expires := time.Unix(1900000000, 7)
	in := approvalct.Response{Generation: 9, ExpiresAt: expires,
		Workspaces: []approvalct.Workspace{{WorkspaceID: "plain", Root: "/plain", Access: "read"}, {WorkspaceID: "git", Root: "/git", Access: "write", GitCommonDirectory: "/common", HistoryApproved: true}},
		Excluded:   []string{"git", "plain", "git"}}
	want := publication.Grant{Generation: 9, ExpiresAt: expires,
		Workspaces: []publication.GrantWorkspace{{WorkspaceID: "plain", Root: "/plain", Access: "read"}, {WorkspaceID: "git", Root: "/git", Access: "write", GitCommonDirectory: "/common", HistoryApproved: true}},
		Excluded:   []string{"git", "plain", "git"}}
	got := Grant(in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("grant %+v", got)
	}
	in.Excluded[0] = "changed"
	if got.Excluded[0] != "git" {
		t.Fatal("grant aliases the published exclusions")
	}
	if empty := Grant(approvalct.Response{}); !reflect.DeepEqual(empty, publication.Grant{}) {
		t.Fatalf("empty approval %+v", empty)
	}
}

func TestProjectFailsClosedWithoutTheBoundSlot(t *testing.T) {
	if _, err := Project(approvalct.Contract{})(context.Background(), publication.AgentProject{OwnerID: "owner", WorkspaceID: "work", Root: "/work", Sandbox: "read-only"}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}
