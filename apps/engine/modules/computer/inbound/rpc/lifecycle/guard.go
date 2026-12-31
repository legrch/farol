package lifecycle

import (
	"context"
	"maps"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/pkg/envelope"
)

// classes are the calls that are more to the membership than work inside the
// fence. A lookup in the operations log is not among them: it finds something
// out.
var classes = map[string]lifecycle.Class{
	"operation.log.append":      lifecycle.Recording,
	"operation.log.labels":      lifecycle.Recording,
	"operation.log.flush":       lifecycle.Recording,
	"computer.workspace.search": lifecycle.Searching,
}

// classOf is the class of the method. What a method says of itself comes before
// that of a change: one that settles is told of a Stop.
func classOf(name string, method envelope.Method) lifecycle.Class {
	class := classes[name]
	if method.Settles && class != lifecycle.Recording && class != lifecycle.Searching {
		return lifecycle.Settling
	}
	return class
}

// Sessions makes the method set of one connection over the shared one, and what
// runs once every call of that connection has returned. connect makes the
// connection's membership, and open opens the methods of its server.
func Sessions(connect func() *lifecycle.Service, open func(Membership) (map[string]envelope.Method, error)) func(map[string]envelope.Method) (map[string]envelope.Method, func()) {
	return func(shared map[string]envelope.Method) (map[string]envelope.Method, func()) {
		member := connect()
		own, err := open(member)
		if err != nil {
			// Nobody could join, so nothing is served.
			return nil, closing(member)
		}
		methods := maps.Clone(shared)
		for name, method := range methods {
			method.Handle = guarded(member, classOf(name, method), method.Handle)
			methods[name] = method
		}
		maps.Copy(methods, own)
		return methods, closing(member)
	}
}

// closing is what runs once every call of the member's connection has returned.
func closing(member *lifecycle.Service) func() {
	return func() { _, _ = member.End(context.Background(), lifecycle.EndCommand{}) }
}

type handler = func(context.Context, envelope.Request) (*envelope.Outcome, error)

// guarded runs a call as the membership serves its class, and answers what the
// membership refused.
func guarded(member *lifecycle.Service, class lifecycle.Class, next handler) handler {
	return func(ctx context.Context, r envelope.Request) (out *envelope.Outcome, failed error) {
		serving := lifecycle.For(member, func(ctx context.Context, under lifecycle.Under) {
			if under.Stands != nil {
				ctx = envelope.WithStop(ctx, under.Stands)
			}
			if under.Ending != nil {
				r.Ending = under.Ending
			}
			out, failed = next(ctx, r)
		})
		if _, err := serving.Serve(ctx, lifecycle.ServeCommand{Class: class, SaysOutcome: r.OperationID != ""}); err != nil {
			return envelope.Refusal(err)
		}
		return out, failed
	}
}
