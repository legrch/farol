// Package route is the desktop adapter of the Route B turns: the chat.route.*
// methods over the one owner of their state, and the queue that owner asks the
// desktop through. The methods carry IDs, digests, counts and closed words only.
// The desktop app does not call them yet.
//
// A method that writes to the disk or waits for the desktop runs beside the pipe
// reader; its refusal under backpressure ran nothing.
//
// What Go still holds when a method's answer was lost after its effect, and what
// frees it. A lost call is never sent again.
//
//	receive     a reservation of its thread and a slot, under an ID the desktop
//	            does not know: nothing before the launch ends.
//	admit       the admitted turn and its record: lost, or the expiry.
//	abandon     nothing
//	begin       the claimed turn and its task marked running: refuse ends the
//	            turn; the task stays running with nothing in flight, as after
//	            any refusal.
//	start       the launched turn: settle.
//	refuse      nothing
//	call        a pending call the desktop cannot name: lost or settle.
//	output      the accepted output and a round the desktop cannot name: settle;
//	            the expiry ends the host side.
//	finish      nothing
//	deliver     nothing
//	break       nothing
//	grant       a Send that counts as possible: settle. Nothing can report it, so
//	            the record stays and the task ends unknown.
//	report      nothing
//	settle      nothing, unless a call was pending: its output, lost while its
//	            response is being written, or the expiry.
//	lost        nothing
//	cancel      one Stop that is out, ended by its answer or its bound; another
//	            cancel joins it.
//	summarize   the thread, held for a summary the desktop cannot name: nothing
//	            before the launch ends.
//	summarized  nothing
//	drain       nothing
//	next        the item: a Stop ends unknown at its bound, and an end is not
//	            told again.
//	stopped     nothing
package route

import (
	"context"
	"errors"
	"strconv"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	owner "github.com/legrch/farol/modules/chat/app/services/route"
	"github.com/legrch/farol/modules/chat/domain/turn"
	"github.com/legrch/farol/transport/desktop"
)

type adapter struct {
	// service is nil in a launch that has no state directory.
	service *owner.Service
	queue   *Queue
	// cancelWait bounds how long one cancel waits for its Stop.
	cancelWait time.Duration
}

// Methods exposes the turn service and its queue. Without a service, which is a
// launch without a state directory, every method is refused as unavailable.
func Methods(service *owner.Service, queue *Queue) map[string]desktop.Method {
	return methods(adapter{service: service, queue: queue, cancelWait: cancelWait})
}

func methods(a adapter) map[string]desktop.Method {
	return map[string]desktop.Method{
		"chat.route.receive":    effect(a, "ChatRouteReceive", false, a.receive),
		"chat.route.admit":      effect(a, "ChatRouteAdmit", true, a.admit),
		"chat.route.abandon":    effect(a, "ChatRouteTurn", false, a.abandon),
		"chat.route.begin":      effect(a, "ChatRouteTurn", true, a.begin),
		"chat.route.start":      effect(a, "ChatRouteTurn", true, a.start),
		"chat.route.refuse":     effect(a, "ChatRouteRefuse", true, a.refuse),
		"chat.route.call":       effect(a, "ChatRouteCall", false, a.call),
		"chat.route.output":     effect(a, "ChatRouteReplay", false, a.output),
		"chat.route.finish":     effect(a, "ChatRouteRound", false, a.finish),
		"chat.route.deliver":    effect(a, "ChatRouteDeliver", false, a.deliver),
		"chat.route.break":      effect(a, "ChatRouteTurn", false, a.breakStream),
		"chat.route.grant":      effect(a, "ChatRouteGrant", false, a.grant),
		"chat.route.report":     effect(a, "ChatRouteReport", false, a.report),
		"chat.route.settle":     effect(a, "ChatRouteSettle", true, a.settle),
		"chat.route.lost":       effect(a, "ChatRouteRound", true, a.lost),
		"chat.route.cancel":     effect(a, "ChatRouteCancel", true, a.cancel),
		"chat.route.summarize":  effect(a, "ChatRouteThread", false, a.summarize),
		"chat.route.summarized": effect(a, "ChatRouteSummarized", false, a.summarized),
		"chat.route.inspect":    read(a, "ChatRouteThread", false, a.inspect),
		"chat.route.drain":      effect(a, "Empty", false, a.drain),
		"chat.route.next":       read(a, "Empty", true, a.next),
		"chat.route.stopped":    effect(a, "ChatRouteStopped", false, a.stopped),
	}
}

// handler is one method over its decoded body.
type handler[T any] func(context.Context, T) (*desktop.Outcome, error)

// effect is a method that may change a turn. waits says that it writes to the
// disk or waits for the desktop. Nothing deduplicates its operation identity: a
// lost answer is never resent.
func effect[T any](a adapter, shape string, waits bool, handle handler[T]) desktop.Method {
	return desktop.Method{Concurrent: waits, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if r.OperationID == "" || desktop.DecodeBody(r, shape, &body) != nil {
			return desktop.InvalidRequest()
		}
		if a.service == nil {
			return unavailable()
		}
		return handle(ctx, body)
	}}
}

// read is a method that carries no operation identity.
func read[T any](a adapter, shape string, waits bool, handle handler[T]) desktop.Method {
	return desktop.Method{Concurrent: waits, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if !desktop.DecodeRead(r, shape, &body) {
			return desktop.InvalidRequest()
		}
		if a.service == nil {
			return unavailable()
		}
		return handle(ctx, body)
	}}
}

func unavailable() (*desktop.Outcome, error) {
	return &desktop.Outcome{Status: "unavailable", Code: "route_turn_unavailable"}, nil
}

// refusal answers a turn code as refused under that code. Anything else stays an
// error, which the server reports as unknown.
func refusal(err error) (*desktop.Outcome, error) {
	var code turn.Code
	if errors.As(err, &code) {
		return &desktop.Outcome{Status: "refused", Code: string(code)}, nil
	}
	return nil, err
}

func answer(shape string, value any) (*desktop.Outcome, error) {
	return desktop.ShapedResult(shape, value, nil)
}

// done answers a method that has nothing to say, or its refusal.
func done(err error) (*desktop.Outcome, error) {
	if err != nil {
		return refusal(err)
	}
	return answer("Empty", wire.Empty{})
}

func decimal[T ~uint64](value T) string { return strconv.FormatUint(uint64(value), 10) }

func number[T ~uint64](value string) T { return T(desktop.Uint(value)) }

// present is a field that is absent when there is nothing to say.
func present[T ~string](value T) *string {
	if value == "" {
		return nil
	}
	text := string(value)
	return &text
}

// host is the word of how a host side stands.
func host(value turn.Host) string {
	switch value {
	case turn.HostCompleted:
		return "completed"
	case turn.HostFailed:
		return "failed"
	case turn.HostWaiting:
		return "waiting"
	}
	return "ended"
}
