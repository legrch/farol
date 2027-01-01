package route

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestRequestCarriesEveryValue(t *testing.T) {
	got := request(peer.Route{Transport: "t", SocketPath: "/s", ExpectedCodexHome: "/h", WorkspaceID: "w", ProjectID: "p", ThreadID: "th", TurnID: "tu",
		Project: task.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/git"}, Writer: task.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/git"},
		Sandbox: "read-only", ApprovalPolicy: "on-request", ComputerGeneration: 5, HostGeneration: 6, ApprovedAtMillis: 7, ExpiresAtMillis: 8}, 9)
	want := route.Request{Revision: 9, Transport: "t", SocketPath: "/s", ExpectedCodexHome: "/h", WorkspaceID: "w", ProjectID: "p", ThreadID: "th", TurnID: "tu",
		ProjectRoot: "/project", Project: route.Identity{Device: "1", Inode: "2"}, Writer: route.Identity{Device: "3", Inode: "4"}, GitCommonDirectory: "/git",
		Sandbox: "read-only", ApprovalPolicy: "on-request", ComputerGeneration: 5, HostGeneration: 6, ApprovedAt: time.UnixMilli(7), ExpiresAt: time.UnixMilli(8)}
	if got != want {
		t.Fatalf("%+v", got)
	}
}

func TestRecordRefusesAnAbsentContract(t *testing.T) {
	ctx, s := context.Background(), Client{}
	if _, err := s.Record(ctx, peer.Route{}, 1); err == nil {
		t.Error("record")
	}
}
