package route

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAnswersKeepTheirMeaning(t *testing.T) {
	for in, want := range map[route.Status]task.RouteStatus{route.Done: task.RouteDone, route.Refused: task.RouteRefused, route.Unknown: task.RouteUnknown, 0: 0, 99: 0} {
		if got, err := answer(route.Response{Status: in, Code: "code"}, nil); err != nil || got != (peer.RouteAnswer{Status: want, Code: "code"}) {
			t.Error(in, got, err)
		}
	}
	lost := errors.New("lost")
	if got, err := answer(route.Response{Status: route.Done}, lost); err != lost || got != (peer.RouteAnswer{}) {
		t.Error(got, err)
	}
}

// A closed desktop admits no change, and what is only looked at is none.
func TestTheConnectionIsToldOfAChangeAlone(t *testing.T) {
	ctx, closed := context.Background(), false
	var told []bool
	s := Client{Closed: func() bool { return closed }, Commanded: func(_ context.Context, answered bool) { told = append(told, answered) }}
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
