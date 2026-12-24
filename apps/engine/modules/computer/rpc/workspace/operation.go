package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktopenvelope "github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/netgex/rpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var (
	errUnavailable = failure.New(failure.Unavailable, "capability_unavailable")
	errUnadmitted  = errors.New("not a request of this Computer call")
	errEnvelope    = errors.New("invalid envelope of a Computer call")
	errUnasked     = errors.New("Computer call without its caller")
	errMissing     = errors.New("missing Computer result")
	errCrossed     = errors.New("crossed Computer result")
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
	// staying asks for the caller again once the lease was taken.
	staying bool
	// envelope checks what came around an admitted body. errUnadmitted refuses
	// the request as the body itself would be. Nil checks nothing.
	envelope func(desktopenvelope.Request, wire.Context) error
	// refusal is a refusal as the wire spells it.
	refusal func(*Body, *workspacect.Failure) any
	// result is an answer as the wire spells it.
	result func(Out) (any, error)
}

// call is what one call carries beside its request: the factory that takes the
// lease of this one operation, and its refusals. Nothing of it outlives the call.
type call[Request any] struct {
	resolve    workspacect.Factory[Request]
	refuse     func(code, source string) *refusal
	classified func(error) *refusal
	// left is the refusal of a caller that left before the use case was asked.
	left func() *refusal
	// staying asks for the caller again once the lease was taken.
	staying bool
}

type callKey struct{}

// serve is the desktop method of the opened call named outer. It is nil when
// boot did not open it, and then nothing serves the name.
func serve[Request, Body any, Out proto.Message](opened map[string]rpc.Method, outer string, o operation[Body, Out]) func(workspacect.Factory[Request], wire.Context) desktopenvelope.Method {
	method, ok := opened[outer]
	if !ok {
		return nil
	}
	// peer must be the incarnation the server was built with. It carries
	// correlation only; no root, grant or home is admitted on this wire.
	return func(resolve workspacect.Factory[Request], peer wire.Context) desktopenvelope.Method {
		return desktopenvelope.Method{Handle: func(ctx context.Context, request desktopenvelope.Request) (*desktopenvelope.Outcome, error) {
			data, err := ask(ctx, method, o, resolve, peer, request)
			if err != nil {
				return desktopenvelope.Result(nil, err)
			}
			return &desktopenvelope.Outcome{Status: "ok", Data: data}, nil
		}}
	}
}

// ask admits the body, calls the method once and bounds its answer. No error
// starts a second call.
func ask[Request, Body any, Out proto.Message](ctx context.Context, method rpc.Method, o operation[Body, Out], resolve workspacect.Factory[Request], peer wire.Context, request desktopenvelope.Request) (json.RawMessage, error) {
	body, err := o.admit(request, peer)
	if err != nil {
		return nil, err
	}
	left := func() *refusal { return o.refuse(body, "WORKSPACE_REQUEST_CANCELLED", o.departed) }
	if ctx.Err() != nil {
		return nil, left()
	}
	if resolve == nil {
		return nil, errUnavailable
	}
	// The admitted values are decoded, not the bytes they came in: protobuf JSON
	// refuses spellings of a number that the schema admits.
	admitted, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, callKey{}, call[Request]{
		resolve:    resolve,
		refuse:     func(code, source string) *refusal { return o.refuse(body, code, source) },
		classified: func(err error) *refusal { return o.classified(body, err) },
		left:       left,
		staying:    o.staying,
	})
	// The method starts when it has its request. A call that ended before that,
	// whoever ended it, acted on nothing; after that the method's own answer
	// stands. Call decodes nothing for a caller that left or once it returned.
	started := false
	message, err := method.Call(ctx, nil, func(in proto.Message) error {
		err := protojson.Unmarshal(admitted, in)
		started = err == nil
		return err
	})
	if err != nil {
		if !started && (ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			return nil, left()
		}
		return nil, err
	}
	output, ok := message.(Out)
	if !ok {
		return nil, errInvalid
	}
	shown, err := o.result(output)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(shown)
	if err != nil {
		return nil, err
	}
	if wire.Validate("Computer"+o.name+"Response", data) != nil {
		return nil, errInvalid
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
	if ipc.ValidateJSON(request.Body) != nil || wire.Validate("Computer"+o.name+"Request", request.Body) != nil {
		return nil, o.refuse(nil, o.invalid, "transport")
	}
	body := new(Body)
	if err := json.Unmarshal(request.Body, body); err != nil {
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

// lease asks the factory for the contract of this one operation. It never
// caches one, takes a second lease after a failure, or admits an owner from the
// IDs of the request, which is the factory's own copy.
func lease[Request any](ctx context.Context, request Request) (*workspacect.Contract, call[Request], error) {
	asked, ok := ctx.Value(callKey{}).(call[Request])
	if !ok {
		return nil, asked, errUnasked
	}
	// An interceptor may have given the method a context of its own.
	if ctx.Err() != nil {
		return nil, asked, asked.left()
	}
	contract, err := asked.resolve(ctx, request)
	if err != nil {
		return nil, asked, asked.failed(err)
	}
	if asked.staying && ctx.Err() != nil {
		return nil, asked, asked.left()
	}
	if contract == nil {
		return nil, asked, errUnavailable
	}
	return contract, asked, nil
}

// failed is the refusal the module decided, or else an unknown outcome: no other
// error says whether anything acted.
func (c call[Request]) failed(err error) error {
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
