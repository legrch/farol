// Package invocation asks a method of a typed contract for one desktop call. The
// closed wire decides which body is admitted and which answer leaves. The module
// spells its refusals; a message spells itself.
package invocation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"connectrpc.com/connect/v2"
	wire "github.com/legrch/farol/gen/desktop/v1"
	methodv1 "github.com/legrch/farol/gen/method/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/netgex/rpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var (
	// ErrBody is a body that the wire does not admit.
	ErrBody = errors.New("invalid body of a call")
	// ErrAnswer is an answer that does not fit the wire. The method has run, so
	// the outcome is not known by it.
	ErrAnswer = errors.New("invalid answer of a call")
)

// Name is the name the contract gives method for the desktop, or "" when it
// gives none.
func Name(method protoreflect.MethodDescriptor) string {
	name, _ := proto.GetExtension(method.Options(), methodv1.E_OuterName).(string)
	return name
}

// Call is one method as the wire of the desktop knows it. Body is its request
// there and Out its answer in the contract. Serving a method whose messages do
// not have the members of the two shapes, or that answers another message,
// panics: its calls would fail, or be lost after it ran.
type Call[Body any, Out proto.Message] struct {
	// Request and Response are the shapes of the wire. Request is left out where
	// Body is the generated type of the wire, which has the name of its shape.
	Request  string
	Response string
	// Ended is the refusal of a call that ended before its method began, whoever
	// ended it: nothing was done. It is left out, and the refusal is then
	// context.Canceled, where the module has no word of its own for it.
	Ended func(*Body) error
	// Replay selects effects whose first answer an identical request may read.
	Replay func(*Body) bool
	// Result is an answer as the wire spells it. It is left out where the
	// message has the members of Response, and then it spells itself.
	Result func(Out) (any, error)
	// Status names the outcome of an answer that is not a plain success: the
	// answer goes with it. It is left out, or answers "", where the outcome is ok.
	// Only a served call has an outcome: Ask returns the answer without it.
	Status func(Out) (status, code string)
}

// request is the shape of the request of a call.
func (c Call[Body, Out]) request() string {
	if c.Request != "" {
		return c.Request
	}
	return reflect.TypeFor[Body]().Name()
}

// Admit is the body of request, which is ErrBody unless it is strict JSON of the
// closed shape. It does not look at the operation ID.
func (c Call[Body, Out]) Admit(request envelope.Request) (*Body, error) {
	if ipc.ValidateJSON(request.Body) != nil || wire.Validate(c.request(), request.Body) != nil {
		return nil, ErrBody
	}
	body := new(Body)
	if err := json.Unmarshal(request.Body, body); err != nil {
		return nil, err
	}
	return body, nil
}

// Ask calls method once with an admitted body and returns its answer in the
// shape of the wire. No error starts a second call. An error of the method comes
// back as it is. It does not tell what Status names: whoever asks a call that has
// one reads the outcome from the answer. A body may carry a secret: never log it
// or its bytes.
func (c Call[Body, Out]) Ask(ctx context.Context, method rpc.Method, body *Body) (json.RawMessage, error) {
	_, data, err := c.ask(ctx, method, "", body)
	return data, err
}

func (c Call[Body, Out]) ask(ctx context.Context, method rpc.Method, operation string, body *Body) (none Out, _ json.RawMessage, _ error) {
	// The admitted values are decoded, not the bytes they came in: protobuf JSON
	// refuses spellings of a number that the schema admits.
	admitted, err := plain(body)
	if err != nil {
		return none, nil, err
	}
	if admitted, err = carried(c.request(), admitted); err != nil {
		return none, nil, err
	}
	// The method starts when it has its request. A call that ended before that
	// acted on nothing; after that the method's own answer stands. Call decodes
	// nothing for a caller that left or once it returned; one that left while it
	// decoded is seen here.
	started, info := false, &connect.CallInfo{}
	if operation != "" {
		info.RequestHeader().Set(operationHeader, operation)
	}
	message, err := method.Call(ctx, info, func(in proto.Message) error {
		if err := protojson.Unmarshal(admitted, in); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		started = true
		return nil
	})
	if err != nil {
		if !started && (ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			return none, nil, c.ended(body)
		}
		return none, nil, err
	}
	out, ok := message.(Out)
	if !ok {
		return none, nil, ErrAnswer
	}
	data, err := c.spell(out)
	if err != nil {
		return none, nil, err
	}
	if wire.Validate(c.Response, data) != nil {
		return none, nil, ErrAnswer
	}
	return out, data, nil
}

// ended is the refusal of a call of body that ended before its method began.
func (c Call[Body, Out]) ended(body *Body) error {
	if c.Ended == nil {
		return context.Canceled
	}
	return c.Ended(body)
}

// plain is the JSON of value with the characters of its text as they are, so raw
// JSON in it keeps its spelling.
func plain(value any) (json.RawMessage, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(value)
	return out.Bytes(), err
}

// spell is the JSON of an answer. In that of a message a 64-bit number is a
// decimal, an absent optional field is left out and any other empty one is there.
// A message holds only valid text: its owner has replaced or refused any other.
func (c Call[Body, Out]) spell(out Out) (json.RawMessage, error) {
	if c.Result != nil {
		shown, err := c.Result(out)
		if err != nil {
			return nil, err
		}
		return json.Marshal(shown)
	}
	data, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(out)
	if err != nil {
		return nil, err
	}
	if data, err = shown(c.Response, data); err != nil {
		return nil, err
	}
	// protojson varies its spaces on purpose; this leaves none.
	return json.Marshal(json.RawMessage(data))
}

// MustFit ends the program over a method that cannot serve the call. What serves
// a method here does it by itself; a package that asks one with Ask does it when
// it takes the method.
func (c Call[Body, Out]) MustFit(method rpc.Method) {
	c.mustFit()
	c.mustServe(method)
}

// mustFit ends the program over a contract that the wire has outgrown, as a bad
// pattern does: whatever composes the method finds it.
func (c Call[Body, Out]) mustFit() {
	if message := c.answers(); c.Result == nil && !fits(message, c.Response) {
		panic("invocation: " + string(message.FullName()) + " does not have the fields of " + c.Response)
	}
}

// mustServe ends the program over a method that takes no such request, or that
// answers another message than Out: that would be known only after it ran.
func (c Call[Body, Out]) mustServe(method rpc.Method) {
	name, asked := string(method.Descriptor().FullName()), method.Descriptor().Input()
	if !takes(asked, c.request()) {
		panic("invocation: " + name + " has no field for a member of " + c.request())
	}
	if own, message := method.Descriptor().Output().FullName(), c.answers().FullName(); own != message {
		panic("invocation: " + name + " answers " + string(own) + ", not " + string(message))
	}
}

func (c Call[Body, Out]) answers() protoreflect.MessageDescriptor {
	var out Out
	return out.ProtoReflect().Descriptor()
}

// Failed is the outcome of an error that a call ended with. It returns the error
// when it cannot tell: the server reports that as unknown.
type Failed func(error) (*envelope.Outcome, error)

// Read serves a call without effect: a request with an operation ID is refused
// as an invalid one.
func (c Call[Body, Out]) Read(failed Failed) Served {
	return c.served(false, failed)
}

// Effect serves a call that may change something and must name its operation.
// Nothing here deduplicates that name: the desktop resends no call.
func (c Call[Body, Out]) Effect(failed Failed) Served {
	return c.served(true, failed)
}

func (c Call[Body, Out]) served(effect bool, failed Failed) Served {
	c.mustFit()
	return func(method rpc.Method) envelope.Method {
		c.mustServe(method)
		return envelope.Method{Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			body, err := c.Admit(request)
			if err != nil || (request.OperationID != "") != effect {
				return envelope.InvalidRequest()
			}
			return c.answer(ctx, method, request.OperationID, body, failed)
		}}
	}
}

func (c Call[Body, Out]) answer(ctx context.Context, method rpc.Method, operation string, body *Body, failed Failed) (*envelope.Outcome, error) {
	out, data, err := c.ask(ctx, method, operation, body)
	if err != nil {
		return failed(err)
	}
	outcome := &envelope.Outcome{
		Status: "ok",
		Data:   data,
	}
	if c.Status != nil {
		if status, code := c.Status(out); status != "" {
			outcome.Status, outcome.Code = status, code
		}
	}
	return outcome, nil
}
