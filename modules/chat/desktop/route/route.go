// Package route is the desktop adapter of the Route B turns: the chat.route.*
// methods over the one owner of their state, and the queue that owner asks the
// desktop through. The methods carry IDs, digests, counts and closed words only.
// The desktop app does not call them yet.
//
// A method that writes to the disk or waits for the desktop runs beside the pipe
// reader; its refusal under backpressure ran nothing.
//
// A refused answer says that the step left nothing that is not proven. A turn
// whose record or task write is not proven either way is refused all the same,
// and its method answers with status unknown under the refusal's code, which the
// desktop reads as lost: nothing of the turn is held, but a record may stay and
// refuses a repeat, and a task may stay marked. Only admit, begin and start can
// answer so.
//
// What Go still holds when a method's answer was lost after its effect, and what
// frees it. A lost call is never sent again.
//
//	receive     a reservation of its thread and a slot, under an ID the desktop
//	            does not know: nothing before the launch ends.
//	admit       the admitted turn and its record: lost, or the expiry. Answered
//	            unknown under a turn code: nothing.
//	abandon     nothing
//	begin       the claimed turn and its task marked running: refuse ends the
//	            turn; the task stays running with nothing in flight, as after
//	            any refusal. Answered unknown under a turn code: no turn. A task
//	            admitted late is left idle by Go, and its thread takes no turn
//	            until then.
//	start       the launched turn: settle. Answered unknown under a turn code:
//	            nothing.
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
//	next        the item: a Stop ends unknown at its bound, and an end or a
//	            change is not told again.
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

// Turns is the desktop side of one launch's turn service: its methods and its
// close.
type Turns struct {
	// service is nil in a launch that has no state directory.
	service *owner.Service
	queue   *Queue
	// tasks is what the service's task calls run on.
	tasks workers
	// admitted counts the handlers of the mutations.
	admitted barrier
	// cancelWait bounds how long one cancel waits for its Stop, closeWait each
	// step of the close.
	cancelWait, closeWait time.Duration
}

// workers is where the task calls of the turn service run. Wait returns once
// none of them runs, also one that outlasted its bound, or with ctx's error.
type workers interface {
	Wait(context.Context) error
}

// New serves the turn service and its queue. Without a service, which is a
// launch without a state directory, every method is refused as unavailable.
func New(service *owner.Service, queue *Queue, tasks workers) *Turns {
	return &Turns{service: service, queue: queue, tasks: tasks, cancelWait: cancelWait, closeWait: closeWait}
}

// Methods exposes the turn service and its queue.
func (t *Turns) Methods() map[string]desktop.Method {
	if t == nil {
		t = &Turns{}
	}
	return map[string]desktop.Method{
		"chat.route.receive":    effect(t, "ChatRouteReceive", false, t.receive),
		"chat.route.admit":      effect(t, "ChatRouteAdmit", true, t.admit),
		"chat.route.abandon":    effect(t, "ChatRouteTurn", false, t.abandon),
		"chat.route.begin":      effect(t, "ChatRouteTurn", true, t.begin),
		"chat.route.start":      effect(t, "ChatRouteTurn", true, t.start),
		"chat.route.refuse":     effect(t, "ChatRouteRefuse", true, t.refuse),
		"chat.route.call":       effect(t, "ChatRouteCall", false, t.call),
		"chat.route.output":     effect(t, "ChatRouteReplay", false, t.output),
		"chat.route.finish":     effect(t, "ChatRouteRound", false, t.finish),
		"chat.route.deliver":    effect(t, "ChatRouteDeliver", false, t.deliver),
		"chat.route.break":      effect(t, "ChatRouteTurn", false, t.breakStream),
		"chat.route.grant":      effect(t, "ChatRouteGrant", false, t.grant),
		"chat.route.report":     effect(t, "ChatRouteReport", false, t.report),
		"chat.route.settle":     effect(t, "ChatRouteSettle", true, t.settle),
		"chat.route.lost":       effect(t, "ChatRouteRound", true, t.lost),
		"chat.route.cancel":     effect(t, "ChatRouteCancel", true, t.cancel),
		"chat.route.summarize":  effect(t, "ChatRouteThread", false, t.summarize),
		"chat.route.summarized": effect(t, "ChatRouteSummarized", false, t.summarized),
		"chat.route.inspect":    read(t, "ChatRouteThread", false, t.inspect),
		"chat.route.drain":      effect(t, "Empty", false, t.drain),
		"chat.route.next":       read(t, "Empty", true, t.next),
		"chat.route.stopped":    effect(t, "ChatRouteStopped", false, t.stopped),
	}
}

// handler is one method over its decoded body.
type handler[T any] func(context.Context, T) (*desktop.Outcome, error)

// effect is a method that may change a turn, so the close refuses it and waits
// for one it admitted. waits says that it writes to the disk or waits for the
// desktop. Nothing deduplicates its operation identity: a lost answer is never
// resent.
func effect[T any](t *Turns, shape string, waits bool, handle handler[T]) desktop.Method {
	return desktop.Method{Concurrent: waits, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if r.OperationID == "" || desktop.DecodeBody(r, shape, &body) != nil {
			return desktop.InvalidRequest()
		}
		if t.service == nil {
			return unavailable()
		}
		if !t.admitted.enter() {
			return &desktop.Outcome{Status: "unavailable", Code: "route_turn_closed"}, nil
		}
		defer t.admitted.leave()
		return handle(ctx, body)
	}}
}

// read is a method that carries no operation identity.
func read[T any](t *Turns, shape string, waits bool, handle handler[T]) desktop.Method {
	return desktop.Method{Concurrent: waits, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if !desktop.DecodeRead(r, shape, &body) {
			return desktop.InvalidRequest()
		}
		if t.service == nil {
			return unavailable()
		}
		return handle(ctx, body)
	}}
}

func unavailable() (*desktop.Outcome, error) {
	return &desktop.Outcome{Status: "unavailable", Code: "route_turn_unavailable"}, nil
}

// refusal answers a turn code under that code: as refused, or as unknown where
// the service says that something may be left. Anything else stays an error,
// which the server reports as unknown.
func refusal(err error) (*desktop.Outcome, error) {
	var code turn.Code
	if !errors.As(err, &code) {
		return nil, err
	}
	status := "refused"
	if errors.Is(err, owner.ErrUnproven) {
		status = "unknown"
	}
	return &desktop.Outcome{Status: status, Code: string(code)}, nil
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
