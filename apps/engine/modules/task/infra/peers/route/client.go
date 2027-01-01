// Package route adapts the Computer's published Task route to the settings owner
// that Task approves a route with.
package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Client asks one contract. An absent contract refuses by itself.
type Client struct {
	Contract *route.Server
	// Closed reports a desktop that quits, or has not said what it knows. It admits
	// no change, so nothing may be given up for one.
	Closed func() bool
	// Commanded is told as a change of the settings begins, and as it was answered.
	// What is only checked changes nothing, and nobody is told of it.
	Commanded func(ctx context.Context, answered bool)
}

var _ peer.RouteSettings = Client{}

func (s Client) commanded(ctx context.Context) (answered func()) {
	if s.Commanded == nil || s.Closed != nil && s.Closed() {
		return func() {}
	}
	s.Commanded(ctx, false)
	return func() { s.Commanded(ctx, true) }
}

var statuses = map[route.Status]task.RouteStatus{
	route.Done: task.RouteDone, route.Refused: task.RouteRefused, route.Unknown: task.RouteUnknown,
}

func answer(response route.Response, err error) (peer.RouteAnswer, error) {
	if err != nil {
		return peer.RouteAnswer{}, err
	}
	return peer.RouteAnswer{Status: statuses[response.Status], Code: response.Code}, nil
}
