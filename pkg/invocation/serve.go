package invocation

import (
	"context"

	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

// Served makes the desktop method of an opened one.
type Served func(rpc.Method) envelope.Method

// Opened are the desktop methods of served that boot opened, by their names. A
// method that it did not open is served nowhere.
func Opened(opened map[string]rpc.Method, served map[string]Served) map[string]envelope.Method {
	methods := make(map[string]envelope.Method, len(served))
	for name, serve := range served {
		if method, ok := opened[name]; ok {
			methods[name] = serve(method)
		}
	}
	return methods
}

// Beside serves the method beside the other calls: it may wait long.
func (s Served) Beside() Served {
	return func(method rpc.Method) envelope.Method {
		served := s(method)
		served.Concurrent = true
		return served
	}
}

// Shared serves a read beside the other shared calls of its connection, up to the
// number the server allows. A call that is served alone, or that has an operation
// ID, waits for them to end; a read served Beside does not.
func (s Served) Shared() Served {
	return func(method rpc.Method) envelope.Method {
		served := s(method)
		served.Shared = true
		return served
	}
}

// Settles serves a method that may wait long for another program and ends that wait
// by itself once Ending of its context is closed.
func (s Served) Settles() Served {
	return func(method rpc.Method) envelope.Method {
		served := s(method)
		handle := served.Handle
		served.Settles = true
		served.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			return handle(context.WithValue(ctx, endingKey{}, request.Ending), request)
		}
		return served
	}
}

// Connected serves a method that leaves something behind for its connection, which it
// finds as Connection of its context.
func (s Served) Connected() Served {
	return func(method rpc.Method) envelope.Method {
		served := s(method)
		handle := served.Handle
		served.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			return handle(context.WithValue(ctx, connectionKey{}, ctx), request)
		}
		return served
	}
}

// Outlives serves a method that is begun and goes on though its caller has gone.
// Connected is asked after it, so that Connection still ends with the connection.
func (s Served) Outlives() Served {
	return func(method rpc.Method) envelope.Method {
		served := s(method)
		handle := served.Handle
		served.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			return handle(context.WithoutCancel(ctx), request)
		}
		return served
	}
}

// Invalid asks instead about a request that would be answered as an invalid one,
// whether the kit refused it before the method or the method did: a caller gets
// what instead returns. Where that is neither an outcome nor an error, the answer
// stays.
func (s Served) Invalid(instead func(context.Context, envelope.Request) (*envelope.Outcome, error)) Served {
	return func(method rpc.Method) envelope.Method {
		served := s(method)
		handle := served.Handle
		served.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			out, err := handle(ctx, request)
			if err != nil || !invalid(out) {
				return out, err
			}
			if other, err := instead(ctx, request); other != nil || err != nil {
				return other, err
			}
			return out, nil
		}
		return served
	}
}

func invalid(out *envelope.Outcome) bool {
	refused, _ := envelope.InvalidRequest()
	return out.Status == refused.Status && out.Code == refused.Code
}

// Within refuses a request whose body is longer than limit bytes as an invalid one.
func (s Served) Within(limit int) Served {
	return func(method rpc.Method) envelope.Method {
		served := s(method)
		handle := served.Handle
		served.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			if len(request.Body) > limit {
				return envelope.InvalidRequest()
			}
			return handle(ctx, request)
		}
		return served
	}
}

// Gone calls left once when the peer that could ask the method has gone.
func (s Served) Gone(left func()) Served {
	return func(method rpc.Method) envelope.Method {
		served := s(method)
		served.PeerGone = left
		return served
	}
}

// Lane lets the desktop number the calls of the method on their own, under name: a
// read that waits long then holds back no place of the others. The request that
// takes a place is the one of the call. The contract names it as the wire does;
// serving a method whose contract does not panics.
func (s Served) Lane(name string) Served {
	return func(method rpc.Method) envelope.Method {
		asked := method.Descriptor().Input()
		body := string(asked.Name())
		if !takes(asked, body) {
			panic("invocation: " + string(asked.FullName()) + " is not named as a request of the wire")
		}
		served := s(method)
		served.Lane = envelope.Lane{
			Name: name,
			Body: body,
		}
		return served
	}
}
