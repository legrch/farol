package route

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	routect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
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
	for in, want := range map[routect.Status]task.RouteStatus{routect.Done: task.RouteDone, routect.Refused: task.RouteRefused, routect.Unknown: task.RouteUnknown, 0: 0, 99: 0} {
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

// A closed desktop admits no change, and what is only looked at is none.
func TestTheConnectionIsToldOfAChangeAlone(t *testing.T) {
	ctx, closed := context.Background(), false
	var told []bool
	s := Settings{Closed: func() bool { return closed }, Commanded: func(_ context.Context, answered bool) { told = append(told, answered) }}
	_, _ = s.Facts(ctx)
	_, _ = s.Admits(ctx)
	if len(told) != 0 {
		t.Error("told of a look", told)
	}
	_, _ = s.Record(ctx, peer.Route{}, 1)
	_, _ = s.Clear(ctx)
	if !slices.Equal(told, []bool{false, true, false, true}) {
		t.Error(told)
	}
	closed, told = true, nil
	_, _ = s.Record(ctx, peer.Route{}, 1)
	_, _ = s.Clear(ctx)
	if len(told) != 0 {
		t.Error("told by a closed desktop", told)
	}
}
