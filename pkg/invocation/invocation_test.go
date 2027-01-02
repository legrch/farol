package invocation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
)

const (
	id   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	body = `{"operationId":"` + id + `"}`
)

var (
	errEnded  = errors.New("ended")
	errBroken = errors.New("broken")
)

// ledger is a service that counts its calls and answers what a test says.
type ledger struct {
	chatv1connect.OperationServiceHandler
	calls int
	// operation is the ID that the last call named, and ending what told it that its
	// connection stops.
	operation string
	ending    <-chan struct{}
	// connection is that of the last call.
	connection context.Context
	answer     func() (*chatv1.OperationRecord, error)
}

func (l *ledger) Acknowledge(ctx context.Context, in *chatv1.OperationKey) (*chatv1.OperationRecord, error) {
	l.calls++
	l.operation, l.ending, l.connection = Operation(ctx), Ending(ctx), Connection(ctx)
	if l.answer != nil {
		return l.answer()
	}
	return &chatv1.OperationRecord{
		OperationId: in.GetOperationId(),
		Kind:        "readonly",
		Phase:       "prepared",
		CreatedAt:   "then",
		UpdatedAt:   "now",
	}, nil
}

var acknowledge = Call[wire.ChatOperationKey, *chatv1.OperationRecord]{
	Request:  "ChatOperationKey",
	Response: "ChatOperationRecord",
	Ended:    func(*wire.ChatOperationKey) error { return errEnded },
}

func opened(t *testing.T, service *ledger, chain ...connect.ServerInterceptor) rpc.Method {
	t.Helper()
	server := connect.NewServer(chain...)
	chatv1connect.RegisterOperationServiceHandler(server, service)
	methods, err := rpc.Bind(server, Name, chatv1connect.OperationServiceAcknowledgeProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return methods["chat.operation.acknowledge"]
}

// around is an interceptor that does one thing with a call.
func around(do func(ctx context.Context, next func() error) error) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			return do(ctx, func() error { return next(ctx, spec, stream) })
		}
	}
}

func passed(err error) (*envelope.Outcome, error) { return nil, err }

// leaving is a caller that leaves while its request is decoded: right after the
// call looked for the last time whether it is still there.
type leaving struct {
	context.Context
	decoding bool
	left     bool
}

func (l *leaving) Err() error {
	if l.left {
		return context.Canceled
	}
	l.left = l.decoding
	return nil
}

// asking tells when the method asks for its request.
type asking struct {
	connect.ServerStream
	decoding *bool
}

func (a asking) Receive(message any) error {
	*a.decoding = true
	return a.ServerStream.Receive(message)
}

func TestAMethodWithoutANameHasNone(t *testing.T) {
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:        proto.String("plain.proto"),
		Syntax:      proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("Empty")}},
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name: proto.String("Plain"),
			Method: []*descriptorpb.MethodDescriptorProto{
				{Name: proto.String("Call"), InputType: proto.String(".Empty"), OutputType: proto.String(".Empty")}},
		}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if name := Name(file.Services().Get(0).Methods().Get(0)); name != "" {
		t.Error(name)
	}
	if name := Name(chatv1.File_chat_v1_operation_proto.Services().Get(0).Methods().ByName("Read")); name != "chat.operation.read" {
		t.Error(name)
	}
}

// A request that is not one of the method reaches nothing.
func TestOnlyAnAdmittedRequestIsAsked(t *testing.T) {
	service := &ledger{}
	method := opened(t, service)
	effect, read := acknowledge.Effect(passed)(method), acknowledge.Read(passed)(method)
	for name, test := range map[string]struct {
		method    envelope.Method
		body      string
		operation string
		calls     int
	}{
		"effect":                         {effect, body, "operation", 1},
		"effect without an operation ID": {effect, body, "", 0},
		"read":                           {read, body, "", 1},
		"read with an operation ID":      {read, body, "operation", 0},
		"no body":                        {effect, ``, "operation", 0},
		"another shape":                  {effect, `{}`, "operation", 0},
		"a field twice":                  {effect, `{"operationId":"` + id + `","operationId":"` + id + `"}`, "operation", 0},
		"a name of the contract":         {effect, `{"operation_id":"` + id + `"}`, "operation", 0},
	} {
		service.calls = 0
		out, err := test.method.Handle(context.Background(), envelope.Request{
			OperationID: test.operation,
			Body:        json.RawMessage(test.body),
		})
		if err != nil || service.calls != test.calls {
			t.Fatal(name, out, err, service.calls)
		}
		if test.calls == 1 && (out.Status != "ok" || string(out.Data) != `{"operationId":"`+id+`","kind":"readonly","phase":"prepared","createdAt":"then","updatedAt":"now"}`) {
			t.Error(name, out.Status, string(out.Data))
		}
		if test.calls == 0 && (out.Status != "refused" || out.Code != "invalid_ingress_request" || out.Data != nil) {
			t.Error(name, out)
		}
	}
}

func TestAnAnswerOutsideItsShapeIsNoAnswer(t *testing.T) {
	service := &ledger{answer: func() (*chatv1.OperationRecord, error) { return &chatv1.OperationRecord{OperationId: "short"}, nil }}
	out, err := acknowledge.Effect(passed)(opened(t, service)).Handle(context.Background(), envelope.Request{
		OperationID: "operation",
		Body:        json.RawMessage(body),
	})
	if out != nil || !errors.Is(err, ErrAnswer) || service.calls != 1 {
		t.Error(out, err, service.calls)
	}
}

// folders is a service whose contract names the request as the wire does.
type folders struct {
	computerv1connect.FolderServiceHandler
}

func (folders) Check(context.Context, *computerv1.FolderCheckRequest) (*computerv1.FolderAnswer, error) {
	return nil, errBroken
}

// A body that is too long reaches no method and spends no operation ID.
func TestABodyIsAdmittedOnlyWithinItsLimit(t *testing.T) {
	service, claims := &ledger{}, fence.New()
	served := acknowledge.Once(claims.Claim, "repeated", passed).Beside()
	method := opened(t, service)
	request := envelope.Request{
		OperationID: "one",
		Body:        json.RawMessage(body),
	}
	if out, err := served.Within(len(body)-1)(method).Handle(t.Context(), request); err != nil || out.Status != "refused" || service.calls != 0 {
		t.Fatal(out, err, service.calls)
	}
	exact := served.Within(len(body))(method)
	if out, err := exact.Handle(t.Context(), request); err != nil || out.Status != "ok" || service.calls != 1 || !exact.Concurrent {
		t.Fatal(out, err, service.calls)
	}
}

// An answer may be a refusal by itself, and it keeps what it says.
func TestAnAnswerMayNameItsOutcome(t *testing.T) {
	judged := acknowledge
	judged.Status = func(out *chatv1.OperationRecord) (string, string) {
		if out.GetPhase() == "prepared" {
			return "refused", "not_begun"
		}
		return "", "unused"
	}
	service := &ledger{}
	method := judged.Read(passed)(opened(t, service))
	request := envelope.Request{Body: json.RawMessage(body)}
	if out, err := method.Handle(t.Context(), request); err != nil || out.Status != "refused" || out.Code != "not_begun" || len(out.Data) == 0 {
		t.Fatal(out, err)
	}
	service.answer = func() (*chatv1.OperationRecord, error) {
		return &chatv1.OperationRecord{
			OperationId: id,
			Kind:        "readonly",
			Phase:       "result_retained",
			CreatedAt:   "then",
			UpdatedAt:   "now",
		}, nil
	}
	if out, err := method.Handle(t.Context(), request); err != nil || out.Status != "ok" || out.Code != "" {
		t.Fatal(out, err)
	}
}

// The generated type of a body has the name of its shape, which the call then
// need not state.
func TestACallTakesTheShapeOfItsRequestFromItsBody(t *testing.T) {
	named := acknowledge
	named.Request = ""
	service := &ledger{}
	served := named.Effect(passed)(opened(t, service))
	for request, want := range map[string]string{
		body: "ok",
		`{}`: "refused",
	} {
		out, err := served.Handle(t.Context(), envelope.Request{
			OperationID: "one",
			Body:        json.RawMessage(request),
		})
		if err != nil || out.Status != want {
			t.Fatal(request, out, err)
		}
	}
}
