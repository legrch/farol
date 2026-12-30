// Package invocation asks a method of a typed contract for one desktop call. The
// closed wire decides which body is admitted and which answer leaves. The module
// spells its refusals; a message spells itself.
package invocation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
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

// operationHeader carries the operation ID of an effect beside its request: a
// contract describes what is asked, and the ID names the asking.
const operationHeader = "Operation-Id"

// Operation is the operation ID of the call that ctx belongs to, or "" for a
// read. It is what the caller sent: a method that keeps it judges its form.
func Operation(ctx context.Context) string {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return ""
	}
	return info.RequestHeader().Get(operationHeader)
}

type endingKey struct{}

// Ending is closed when the connection that the call of ctx came over is being
// stopped. It is nil, which never ends, for a method that is not served with
// Settles.
func Ending(ctx context.Context) <-chan struct{} {
	ending, _ := ctx.Value(endingKey{}).(<-chan struct{})
	return ending
}

type connectionKey struct{}

// Connection is the context of the connection that the call of ctx came over: every
// call of one connection has the same one, it ends with the connection, and ctx may
// end before it. It is nil for a method that is not served with Connected.
func Connection(ctx context.Context) context.Context {
	connection, _ := ctx.Value(connectionKey{}).(context.Context)
	return connection
}

// Call is one method as the wire of the desktop knows it. Body is its request
// there and Out its answer in the contract. Serving a method whose messages do
// not have the members of Request and Response, or that answers another message,
// panics: its calls would fail, or be lost after it ran.
type Call[Body any, Out proto.Message] struct {
	// Request and Response are the shapes of the wire.
	Request, Response string
	// Ended is the refusal of a call that ended before its method began, whoever
	// ended it: nothing was done.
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

// Admit is the body of request, which is ErrBody unless it is strict JSON of the
// closed shape. It does not look at the operation ID.
func (c Call[Body, Out]) Admit(request envelope.Request) (*Body, error) {
	if ipc.ValidateJSON(request.Body) != nil || wire.Validate(c.Request, request.Body) != nil {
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
	if admitted, err = carried(c.Request, admitted); err != nil {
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
			return none, nil, c.Ended(body)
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
	if !takes(asked, c.Request) {
		panic("invocation: " + name + " has no field for a member of " + c.Request)
	}
	if own, message := method.Descriptor().Output().FullName(), c.answers().FullName(); own != message {
		panic("invocation: " + name + " answers " + string(own) + ", not " + string(message))
	}
}

func (c Call[Body, Out]) answers() protoreflect.MessageDescriptor {
	var out Out
	return out.ProtoReflect().Descriptor()
}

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

// Failed is the outcome of an error that a call ended with. It returns the error
// when it cannot tell: the server reports that as unknown.
type Failed func(error) (*envelope.Outcome, error)

// Read serves a call without effect: a request with an operation ID is refused
// as an invalid one.
func (c Call[Body, Out]) Read(failed Failed) Served { return c.served(false, failed) }

// Effect serves a call that may change something and must name its operation.
// Nothing here deduplicates that name: the desktop resends no call.
func (c Call[Body, Out]) Effect(failed Failed) Served { return c.served(true, failed) }

type receipt struct {
	digest  [sha256.Size]byte
	ready   chan struct{}
	outcome *envelope.Outcome
	err     error
}

// Adapters may annotate their copy of an outcome before sending it.
func (r *receipt) answer() (*envelope.Outcome, error) {
	if r.outcome == nil {
		return nil, r.err
	}
	out := *r.outcome
	out.Data = bytes.Clone(out.Data)
	return &out, r.err
}

// Once serves an effect whose operation ID claim spends before the method is
// asked. A spent ID answers unknown unless Replay retained this exact call.
// A duplicate may wait for the first answer but can never perform the effect.
func (c Call[Body, Out]) Once(claim func(string) error, repeated string, failed Failed) Served {
	c.mustFit()
	return func(method rpc.Method) envelope.Method {
		c.mustServe(method)
		var mu sync.Mutex
		receipts := make(map[string]*receipt)
		return envelope.Method{Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			body, err := c.Admit(request)
			if err != nil || request.OperationID == "" {
				return envelope.InvalidRequest()
			}
			if c.Replay != nil && c.Replay(body) {
				digest := sha256.Sum256(request.Body)
				mu.Lock()
				prior := receipts[request.OperationID]
				if prior != nil && prior.digest == digest {
					mu.Unlock()
					select {
					case <-prior.ready:
						return prior.answer()
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				err = claim(request.OperationID)
				if err == nil {
					r := &receipt{digest: digest, ready: make(chan struct{})}
					receipts[request.OperationID] = r
					mu.Unlock()
					defer close(r.ready)
					r.outcome, r.err = c.answer(ctx, method, request.OperationID, body, failed)
					return r.answer()
				}
				mu.Unlock()
			} else {
				err = claim(request.OperationID)
			}
			switch {
			case errors.Is(err, fence.ErrReused):
				return &envelope.Outcome{Status: "unknown", Code: repeated}, nil
			case err != nil:
				return envelope.InvalidRequest()
			}
			return c.answer(ctx, method, request.OperationID, body, failed)
		}}
	}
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
		served.Lane = envelope.Lane{Name: name, Body: body}
		return served
	}
}

// Undelivered calls lost when an answer that the method gave as ok did not reach the
// peer: the pipe did not take it, or it was too large to be sent. What such an answer
// hands over is then with nobody. A refusal hands nothing over and is not told.
func (s Served) Undelivered(lost func()) Served {
	return func(method rpc.Method) envelope.Method {
		served := s(method)
		handle := served.Handle
		// answered holds the requests answered as ok whose reply is still under way.
		var mu sync.Mutex
		answered := map[string]struct{}{}
		served.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			outcome, err := handle(ctx, request)
			if err == nil && outcome != nil && outcome.Status == "ok" {
				mu.Lock()
				defer mu.Unlock()
				answered[request.RequestID] = struct{}{}
			}
			return outcome, err
		}
		served.AfterReply = func(request envelope.Request, delivered bool) {
			mu.Lock()
			_, ok := answered[request.RequestID]
			delete(answered, request.RequestID)
			mu.Unlock()
			if ok && !delivered {
				lost()
			}
		}
		return served
	}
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
	outcome := &envelope.Outcome{Status: "ok", Data: data}
	if c.Status != nil {
		if status, code := c.Status(out); status != "" {
			outcome.Status, outcome.Code = status, code
		}
	}
	return outcome, nil
}
