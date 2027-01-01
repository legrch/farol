package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktopenvelope "github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/netgex/rpc"
	"google.golang.org/protobuf/proto"
)

var (
	errUnavailable = failure.New(failure.Unavailable, "capability_unavailable")
	errUnadmitted  = errors.New("not a request of this Computer call")
	errEnvelope    = errors.New("invalid envelope of a Computer call")
	errUnasked     = errors.New("Computer call without its caller")
	errInvalid     = errors.New("invalid Computer result")
)

// operation is one method as the wire of the desktop knows it. Body is its
// request there and Out its answer in the contract.
type operation[Body any, Out proto.Message] struct {
	// name is that of its shapes: Computer<name>Request, Response and Refusal.
	name string
	// invalid is the code for a body that is not admitted.
	invalid string
	// departed is who refuses a caller that left before the use case was asked.
	departed string
	// envelope checks what came around an admitted body. errUnadmitted refuses
	// the request as the body itself would be. Nil checks nothing.
	envelope func(desktopenvelope.Request, wire.Context) error
	// refusal is a refusal as the wire spells it.
	refusal func(*Body, *domain.WorkspaceFailure) any
	// result is an answer as the wire spells it.
	result func(Out) (any, error)
}

// call carries the service and the wire mapping for one request.
type call struct {
	service    workspaces
	refuse     func(code, source string) *refusal
	classified func(error) *refusal
	// left is the refusal of a caller that left before the use case was asked.
	left func() *refusal
}

type callKey struct{}

// serve is the desktop method of the opened call named outer. It is nil when
// boot did not open it, and then nothing serves the name. A method that cannot
// hold the request ends the program.
func serve[Body any, Out proto.Message](opened map[string]rpc.Method, outer string, o operation[Body, Out]) func(Calls, wire.Context) desktopenvelope.Method {
	method, ok := opened[outer]
	if !ok {
		return nil
	}
	o.typed().MustFit(method)
	// peer must be the incarnation the server was built with. It carries
	// correlation only; no root, grant or home is admitted on this wire.
	return func(calls Calls, peer wire.Context) desktopenvelope.Method {
		return desktopenvelope.Method{Handle: func(ctx context.Context, request desktopenvelope.Request) (*desktopenvelope.Outcome, error) {
			data, err := ask(ctx, method, o, calls, peer, request)
			if err != nil {
				var missing *failure.Error
				if errors.As(err, &missing) && missing.Kind() == failure.Unavailable {
					return &desktopenvelope.Outcome{Status: "unavailable", Code: missing.Code()}, nil
				}
				return desktopenvelope.Result(nil, err)
			}
			return &desktopenvelope.Outcome{Status: "ok", Data: data}, nil
		}}
	}
}

// typed is the operation as a call of the shared kit.
func (o operation[Body, Out]) typed() invocation.Call[Body, Out] {
	return invocation.Call[Body, Out]{
		Response: "Computer" + o.name + "Response",
		Ended:    func(body *Body) error { return o.left(body) },
		Result:   o.result,
	}
}

// left is the refusal of a caller that left before the use case was asked.
func (o operation[Body, Out]) left(body *Body) *refusal {
	return o.refuse(body, "WORKSPACE_REQUEST_CANCELLED", o.departed)
}

// ask admits the body, calls the method once and bounds its answer. No error
// starts a second call.
func ask[Body any, Out proto.Message](ctx context.Context, method rpc.Method, o operation[Body, Out], calls Calls, peer wire.Context, request desktopenvelope.Request) (json.RawMessage, error) {
	body, err := o.admit(request, peer)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, o.left(body)
	}
	if calls.service == nil {
		return nil, errUnavailable
	}
	ctx = context.WithValue(ctx, callKey{}, call{
		service:    calls.service,
		refuse:     func(code, source string) *refusal { return o.refuse(body, code, source) },
		classified: func(err error) *refusal { return o.classified(body, err) },
		left:       func() *refusal { return o.left(body) },
	})
	data, err := o.typed().Ask(ctx, method, body)
	if err != nil {
		return nil, err
	}
	// The exact JSON response (including HTML/control escaping and envelope) is
	// bounded before a frame is written. Native byte bounds alone do not suffice.
	encoded, err := json.Marshal(wire.Response{Jsonrpc: "2.0", Id: &request.RequestID, Result: &wire.Outcome{Status: "ok", RequestId: request.RequestID, Context: peer, Data: data}})
	if err != nil {
		return nil, err
	}
	if len(encoded) > ipc.MaxFrameBytes {
		return nil, o.refuse(body, "output_bound", "transport")
	}
	return data, nil
}

// admit is the body the schema of the wire admits.
func (o operation[Body, Out]) admit(request desktopenvelope.Request, peer wire.Context) (*Body, error) {
	body, err := o.typed().Admit(request)
	if errors.Is(err, invocation.ErrBody) {
		return nil, o.refuse(nil, o.invalid, "transport")
	}
	if err != nil {
		return nil, err
	}
	if o.envelope != nil {
		err := o.envelope(request, peer)
		if errors.Is(err, errUnadmitted) {
			return nil, o.refuse(nil, o.invalid, "transport")
		}
		if err != nil {
			return nil, err
		}
	}
	return body, nil
}

// unnumbered admits no operation ID: the call has no effect to name.
func unnumbered(request desktopenvelope.Request, _ wire.Context) error {
	if request.OperationID != "" {
		return errUnadmitted
	}
	return nil
}

// callerOf also checks a context supplied by an interceptor before dispatch.
func callerOf(ctx context.Context) (call, error) {
	asked, ok := ctx.Value(callKey{}).(call)
	if !ok {
		return asked, errUnasked
	}
	if ctx.Err() != nil {
		return asked, asked.left()
	}
	return asked, nil
}

// answer preserves admission refusals and discloses only public file failures.
func (c call) answer(err error, disclose func(error) error) error {
	var admission *workspacesvc.AdmissionError
	if errors.As(err, &admission) {
		if admission.Selection {
			return admission.Cause
		}
		return c.failed(admission.Cause)
	}
	var missing *failure.Error
	if errors.As(err, &missing) && missing.Kind() == failure.Unavailable {
		return missing
	}
	var decided *domain.WorkspaceFailure
	if errors.As(err, &decided) {
		return c.failed(err)
	}
	return c.failed(disclose(err))
}

// failed is the refusal the module decided, or else an unknown outcome: no other
// error says whether anything acted.
func (c call) failed(err error) error {
	if refused := c.classified(err); refused != nil {
		return refused
	}
	return failure.Wrap(failure.Unknown, "computer_workspace_unknown", err)
}

// written reports whether every value is UTF-8. The encoder would replace what
// is not, and the caller would see another value.
func written(values ...string) bool {
	for _, value := range values {
		if !utf8.ValidString(value) {
			return false
		}
	}
	return true
}

// array is a list on the wire, where an empty one is written and never null.
func array[Value any](values []Value) (json.RawMessage, error) {
	if len(values) == 0 {
		return json.RawMessage("[]"), nil
	}
	return json.Marshal(values)
}
