package route

import (
	"context"
	"errors"
	"testing"
	"time"

	routect "github.com/legrch/farol/apps/engine/modules/computer/contracts/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestRequestCarriesEveryValue(t *testing.T) {
	got := request(peer.Route{Transport: "t", SocketPath: "/s", ExpectedCodexHome: "/h", WorkspaceID: "w", ProjectID: "p", ThreadID: "th", TurnID: "tu",
		Project: task.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/git"}, Writer: task.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/git"},
		Sandbox: "read-only", ApprovalPolicy: "on-request", ComputerGeneration: 5, HostGeneration: 6, ApprovedAtMillis: 7, ExpiresAtMillis: 8}, 9)
	want := routect.Request{Revision: 9, Transport: "t", SocketPath: "/s", ExpectedCodexHome: "/h", WorkspaceID: "w", ProjectID: "p", ThreadID: "th", TurnID: "tu",
		ProjectRoot: "/project", Project: routect.Identity{Device: "1", Inode: "2"}, Writer: routect.Identity{Device: "3", Inode: "4"}, GitCommonDirectory: "/git",
		Sandbox: "read-only", ApprovalPolicy: "on-request", ComputerGeneration: 5, HostGeneration: 6, ApprovedAt: time.UnixMilli(7), ExpiresAt: time.UnixMilli(8)}
	if got != want {
		t.Fatalf("%+v", got)
	}
}

func TestAnswersKeepTheirMeaning(t *testing.T) {
	for in, want := range map[routect.Status]peer.RouteStatus{routect.Done: peer.RouteDone, routect.Refused: peer.RouteRefused, routect.Unknown: peer.RouteUnknown, 0: 0, 99: 0} {
		if got, err := answer(routect.Response{Status: in, Code: "code"}, nil); err != nil || got != (peer.RouteAnswer{Status: want, Code: "code"}) {
			t.Error(in, got, err)
		}
	}
	lost := errors.New("lost")
	if got, err := answer(routect.Response{Status: routect.Done}, lost); err != lost || got != (peer.RouteAnswer{}) {
		t.Error(got, err)
	}
}

func TestAnAbsentContractRefuses(t *testing.T) {
	ctx, s := context.Background(), Settings{}
	if _, err := s.Facts(ctx); err == nil {
		t.Error("facts")
	}
	if _, err := s.Admits(ctx); err == nil {
		t.Error("admits")
	}
	if _, err := s.Record(ctx, peer.Route{}, 1); err == nil {
		t.Error("record")
	}
	if _, err := s.Clear(ctx); err == nil {
		t.Error("clear")
	}
}
