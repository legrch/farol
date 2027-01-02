package lifecycle

import (
	"context"
	"maps"

	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/pkg/envelope"
)

// classes are the calls that are more to the membership than work inside the
// fence. A lookup in the operations log is not among them: it finds something
// out.
var classes = map[string]lifecyclesvc.Class{
	"operation.log.append":      lifecyclesvc.Recording,
	"operation.log.labels":      lifecyclesvc.Recording,
	"operation.log.flush":       lifecyclesvc.Recording,
	"computer.workspace.search": lifecyclesvc.Searching,
}

// classOf is the class of the method. What a method says of itself comes before
// that of a change: one that settles is told of a Stop.
func classOf(name string, method envelope.Method) lifecyclesvc.Class {
	class := classes[name]
	if method.Settles && class != lifecyclesvc.Recording && class != lifecyclesvc.Searching {
		return lifecyclesvc.Settling
	}
	return class
}

// Membership lives until the last call on the connection returns.
type Membership interface {
	membership
	End(context.Context, lifecyclesvc.EndCommand) error
}

// Bind attaches one call to the membership of its connection.
type Bind func(func(context.Context, lifecyclesvc.Under)) lifecyclesvc.Serving

// Sessions makes the method set of one connection over the shared one, and what
// runs once every call of that connection has returned. connect makes the
// connection's membership, and open opens the methods of its server.
func Sessions(connect func() (Membership, Bind), open func(*Server) (map[string]envelope.Method, error)) func(map[string]envelope.Method) (map[string]envelope.Method, func()) {
	return func(shared map[string]envelope.Method) (map[string]envelope.Method, func()) {
		member, bind := connect()
		own, err := open(New(member))
		if err != nil {
			// Nobody could join, so nothing is served.
			return nil, closing(member)
		}
		methods := maps.Clone(shared)
		for name, method := range methods {
			method.Handle = guarded(bind, classOf(name, method), method.Handle)
			methods[name] = method
		}
		maps.Copy(methods, own)
		return methods, closing(member)
	}
}

// closing is what runs once every call of the member's connection has returned.
func closing(member Membership) func() {
	return func() {
		_ = member.End(context.Background(), lifecyclesvc.EndCommand{})
	}
}

type handler = func(context.Context, envelope.Request) (*envelope.Outcome, error)

// guarded runs a call as the membership serves its class, and answers what the
// membership refused.
func guarded(bind Bind, class lifecyclesvc.Class, next handler) handler {
	return func(ctx context.Context, r envelope.Request) (out *envelope.Outcome, failed error) {
		serving := bind(func(ctx context.Context, under lifecyclesvc.Under) {
			if under.Stands != nil {
				ctx = envelope.WithStop(ctx, under.Stands)
			}
			if under.Ending != nil {
				r.Ending = under.Ending
			}
			out, failed = next(ctx, r)
		})
		if err := serving.Serve(ctx, lifecyclesvc.ServeCommand{
			Class:       class,
			SaysOutcome: r.OperationID != "",
		}); err != nil {
			return envelope.Refusal(err)
		}
		return out, failed
	}
}
