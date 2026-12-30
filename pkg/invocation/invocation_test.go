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
	return &chatv1.OperationRecord{OperationId: in.GetOperationId(), Kind: "readonly", Phase: "prepared", CreatedAt: "then", UpdatedAt: "now"}, nil
}

var acknowledge = Call[wire.ChatOperationKey, *chatv1.OperationRecord]{
	Request: "ChatOperationKey", Response: "ChatOperationRecord",
	Ended: func(*wire.ChatOperationKey) error { return errEnded },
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
	decoding, left bool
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
		Name: proto.String("plain.proto"), Syntax: proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("Empty")}},
		Service: []*descriptorpb.ServiceDescriptorProto{{Name: proto.String("Plain"), Method: []*descriptorpb.MethodDescriptorProto{
			{Name: proto.String("Call"), InputType: proto.String(".Empty"), OutputType: proto.String(".Empty")}}}},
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
		method          envelope.Method
		body, operation string
		calls           int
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
		out, err := test.method.Handle(context.Background(), envelope.Request{OperationID: test.operation, Body: json.RawMessage(test.body)})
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

// Ended is said only of a call whose method did not begin. After that no end of
// the call is a refusal, and no error asks the method again.
func TestACallThatEndsIsRefusedOnlyBeforeItsMethodBegan(t *testing.T) {
	for name, test := range map[string]struct {
		chain  func(leave func()) connect.ServerInterceptor
		answer error
		calls  int
		want   error
	}{
		"left in the queue": {want: errEnded, chain: func(leave func()) connect.ServerInterceptor {
			return around(func(_ context.Context, next func() error) error { leave(); return next() })
		}},
		"the queue gives up": {want: errEnded, chain: func(func()) connect.ServerInterceptor {
			return around(func(context.Context, func() error) error { return context.DeadlineExceeded })
		}},
		"the queue is broken": {want: errBroken, chain: func(func()) connect.ServerInterceptor {
			return around(func(context.Context, func() error) error { return errBroken })
		}},
		"the answer is lost": {calls: 1, want: context.Canceled, chain: func(leave func()) connect.ServerInterceptor {
			return around(func(ctx context.Context, next func() error) error { _ = next(); leave(); return ctx.Err() })
		}},
		"the method is cancelled": {calls: 1, answer: context.Canceled, want: context.Canceled},
		"the method fails":        {calls: 1, answer: errBroken, want: errBroken},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			service := &ledger{}
			if test.answer != nil {
				service.answer = func() (*chatv1.OperationRecord, error) { return nil, test.answer }
			}
			var chain []connect.ServerInterceptor
			if test.chain != nil {
				chain = append(chain, test.chain(leave))
			}
			out, err := acknowledge.Effect(passed)(opened(t, service, chain...)).Handle(ctx, envelope.Request{OperationID: "operation", Body: json.RawMessage(body)})
			if out != nil || !errors.Is(err, test.want) || service.calls != test.calls || errors.Is(err, errEnded) != (test.want == errEnded) {
				t.Error(out, err, service.calls)
			}
		})
	}
}

func TestACallerThatLeavesWhileItsRequestIsDecodedReachesNoMethod(t *testing.T) {
	spent := 0
	claim := func(string) error { spent++; return nil }
	for name, served := range map[string]Served{"effect": acknowledge.Effect(passed), "once": acknowledge.Once(claim, "repeated", passed)} {
		service, caller := &ledger{}, &leaving{Context: t.Context()}
		method := opened(t, service, func(next connect.ServerFunc) connect.ServerFunc {
			return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
				return next(ctx, spec, asking{stream, &caller.decoding})
			}
		})
		out, err := served(method).Handle(caller, envelope.Request{OperationID: "operation", Body: json.RawMessage(body)})
		if out != nil || !errors.Is(err, errEnded) || service.calls != 0 || !caller.left {
			t.Error(name, out, err, service.calls)
		}
	}
	if spent != 1 {
		t.Error("the operation ID is spent once", spent)
	}
}

func TestAnAnswerOutsideItsShapeIsNoAnswer(t *testing.T) {
	service := &ledger{answer: func() (*chatv1.OperationRecord, error) { return &chatv1.OperationRecord{OperationId: "short"}, nil }}
	out, err := acknowledge.Effect(passed)(opened(t, service)).Handle(context.Background(), envelope.Request{OperationID: "operation", Body: json.RawMessage(body)})
	if out != nil || !errors.Is(err, ErrAnswer) || service.calls != 1 {
		t.Error(out, err, service.calls)
	}
}

// A name that boot did not open has no method, and so is no capability.
func TestOnlyAnOpenedMethodIsServed(t *testing.T) {
	method := opened(t, &ledger{})
	served := map[string]Served{"opened": acknowledge.Effect(passed), "closed": acknowledge.Effect(passed)}
	if got := Opened(map[string]rpc.Method{"opened": method, "unserved": method}, served); len(got) != 1 || got["opened"].Handle == nil {
		t.Error(got)
	}
}

// An operation ID is spent once, before the method, and only by a call that was
// admitted. Every other failure of the claim refuses the call.
func TestAnEffectThatIsServedOnceSpendsItsID(t *testing.T) {
	service, spent := &ledger{}, []string{}
	var refusing error
	method := acknowledge.Once(func(id string) error { spent = append(spent, id); return refusing }, "repeated", passed).Beside()(opened(t, service))
	if !method.Concurrent {
		t.Fatal("not beside the other calls")
	}
	ask := func(operation, body string) *envelope.Outcome {
		t.Helper()
		out, err := method.Handle(t.Context(), envelope.Request{OperationID: operation, Body: json.RawMessage(body)})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := ask("", body); out.Status != "refused" || len(spent) != 0 {
		t.Fatal(out, spent)
	}
	if out := ask("one", `{"other":1}`); out.Status != "refused" || len(spent) != 0 {
		t.Fatal(out, spent)
	}
	if out := ask("one", body); out.Status != "ok" || len(spent) != 1 || service.calls != 1 {
		t.Fatal(out, spent, service.calls)
	}
	refusing = fence.ErrReused
	if out := ask("one", body); out.Status != "unknown" || out.Code != "repeated" {
		t.Fatal(out)
	}
	refusing = fence.ErrInvalid
	if out := ask("two", body); out.Status != "refused" {
		t.Fatal(out)
	}
	if service.calls != 1 {
		t.Fatal(service.calls)
	}
}

// The method that a gone peer leaves tells of it, and serves as it did.
func TestAMethodIsToldThatThePeerHasGone(t *testing.T) {
	told := 0
	served := acknowledge.Effect(passed).Beside()
	method := served.Gone(func() { told++ })(opened(t, &ledger{}))
	if !method.Concurrent || told != 0 || served(opened(t, &ledger{})).PeerGone != nil {
		t.Fatal(method, told)
	}
	method.PeerGone()
	if out, err := method.Handle(t.Context(), envelope.Request{OperationID: "one", Body: json.RawMessage(body)}); err != nil || out.Status != "ok" || told != 1 {
		t.Fatal(out, err, told)
	}
}

// folders is a service whose contract names the request as the wire does.
type folders struct {
	computerv1connect.FolderServiceHandler
}

func (folders) List(context.Context, *computerv1.FolderListRequest) (*computerv1.FolderListAnswer, error) {
	return nil, errBroken
}

// A lane is of the call's own request, and the rest of the method stays.
func TestAMethodHasALaneOfItsOwn(t *testing.T) {
	server := connect.NewServer()
	computerv1connect.RegisterFolderServiceHandler(server, folders{})
	methods, err := rpc.Bind(server, Name, computerv1connect.FolderServiceListProcedure)
	if err != nil {
		t.Fatal(err)
	}
	listing := Call[wire.FolderListRequest, *computerv1.FolderListAnswer]{
		Request: "FolderListRequest", Response: "FolderListAnswer",
		Ended:  func(*wire.FolderListRequest) error { return errEnded },
		Result: func(*computerv1.FolderListAnswer) (any, error) { return nil, errBroken },
	}
	served := listing.Read(passed).Beside()
	method := served.Lane("folders")(methods["computer.folder.list"])
	if method.Lane != (envelope.Lane{Name: "folders", Body: "FolderListRequest"}) || !method.Concurrent || method.Handle == nil {
		t.Fatal(method.Lane, method.Concurrent)
	}
	if lane := served(methods["computer.folder.list"]).Lane; lane != (envelope.Lane{}) {
		t.Fatal("a lane that nobody asked for", lane)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a lane of a request that the wire does not know")
		}
	}()
	acknowledge.Read(passed).Lane("folders")(opened(t, &ledger{}))
}

// Only an answer that was given and is with nobody is told: a refusal hands nothing
// over, and an answer is told of once.
func TestAMethodIsToldThatItsAnswerDidNotArrive(t *testing.T) {
	told, service := 0, &ledger{}
	refuse := func(error) (*envelope.Outcome, error) { return &envelope.Outcome{Status: "refused"}, nil }
	served := acknowledge.Read(refuse).Beside()
	method := served.Undelivered(func() { told++ })(opened(t, service))
	if !method.Concurrent || served(opened(t, service)).AfterReply != nil {
		t.Fatal(method)
	}
	ask := func(id, status string) envelope.Request {
		t.Helper()
		request := envelope.Request{RequestID: id, Body: json.RawMessage(body)}
		if out, err := method.Handle(t.Context(), request); err != nil || out.Status != status {
			t.Fatal(id, out, err)
		}
		return request
	}
	reply := func(request envelope.Request, delivered bool, want int) {
		t.Helper()
		if method.AfterReply(request, delivered); told != want {
			t.Fatal(request.RequestID, delivered, told, want)
		}
	}
	// Two at once: each reply is that of its own request.
	first, second := ask("first", "ok"), ask("second", "ok")
	reply(first, true, 0)
	reply(second, false, 1)
	reply(second, false, 1)
	reply(first, false, 1)
	service.answer = func() (*chatv1.OperationRecord, error) { return nil, errBroken }
	reply(ask("refused", "refused"), false, 1)
	// The answer of a method that fails, and of one that was never asked.
	broken := acknowledge.Read(passed).Undelivered(func() { told++ })(opened(t, service))
	if out, err := broken.Handle(t.Context(), first); err == nil {
		t.Fatal(out)
	}
	broken.AfterReply(first, false)
	reply(envelope.Request{RequestID: "unasked"}, false, 1)
}

// Every kind of effect names its operation to the method; a read names none.
func TestAMethodKnowsTheOperationOfItsCall(t *testing.T) {
	service := &ledger{}
	method := opened(t, service)
	for want, served := range map[string]Served{
		"one": acknowledge.Effect(passed),
		"two": acknowledge.Once(fence.New().Claim, "repeated", passed).Beside(),
		"":    acknowledge.Read(passed),
	} {
		service.operation = "unasked"
		out, err := served(method).Handle(t.Context(), envelope.Request{OperationID: want, Body: []byte(body)})
		if err != nil || out.Status != "ok" || service.operation != want {
			t.Fatal(want, service.operation, out, err)
		}
	}
	if got := Operation(t.Context()); got != "" {
		t.Fatal("an operation outside a call", got)
	}
}

// A method that settles is told of the end of its own connection, and no other is.
func TestAMethodThatSettlesKnowsTheEndOfItsConnection(t *testing.T) {
	service, ending := &ledger{}, make(chan struct{})
	method := opened(t, service)
	request := envelope.Request{Body: json.RawMessage(body), Ending: ending}
	settling := acknowledge.Read(passed).Shared().Settles()(method)
	if !settling.Settles || !settling.Shared || settling.Concurrent {
		t.Fatal(settling)
	}
	if out, err := settling.Handle(t.Context(), request); err != nil || out.Status != "ok" || service.ending == nil {
		t.Fatal(out, err, service.ending)
	}
	select {
	case <-service.ending:
		t.Fatal("an end that has not come")
	default:
	}
	close(ending)
	<-service.ending
	plain := acknowledge.Read(passed)(method)
	if plain.Settles || plain.Shared {
		t.Fatal(plain)
	}
	if out, err := plain.Handle(t.Context(), request); err != nil || out.Status != "ok" || service.ending != nil {
		t.Fatal(out, err, service.ending)
	}
	if Ending(t.Context()) != nil {
		t.Fatal("an end outside a call")
	}
}

// A method that is served so is given its connection, whatever becomes of its call.
func TestAConnectedMethodOutlivesItsCall(t *testing.T) {
	service := &ledger{}
	method := opened(t, service, func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			call, end := context.WithCancel(ctx)
			defer end()
			return next(call, spec, stream)
		}
	})
	connection, leave := context.WithCancel(t.Context())
	defer leave()
	request := envelope.Request{OperationID: "one", Body: json.RawMessage(body)}
	connected := acknowledge.Effect(passed).Beside().Connected()(method)
	for range 2 {
		service.connection = nil
		if out, err := connected.Handle(connection, request); err != nil || out.Status != "ok" || service.connection == nil {
			t.Fatal(out, err, service.connection)
		}
		if service.connection.Done() != connection.Done() || service.connection.Err() != nil {
			t.Fatal("another connection, or one that ended with its call")
		}
	}
	if leave(); service.connection.Err() == nil || !connected.Concurrent {
		t.Fatal("the connection outlived its peer")
	}
	if out, err := acknowledge.Effect(passed)(method).Handle(t.Context(), request); err != nil || out.Status != "ok" || service.connection != nil {
		t.Fatal(out, err, service.connection)
	}
}

// A body that is too long reaches no method and spends no operation ID.
func TestABodyIsAdmittedOnlyWithinItsLimit(t *testing.T) {
	service, claims := &ledger{}, fence.New()
	served := acknowledge.Once(claims.Claim, "repeated", passed).Beside()
	method := opened(t, service)
	request := envelope.Request{OperationID: "one", Body: json.RawMessage(body)}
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
		return &chatv1.OperationRecord{OperationId: id, Kind: "readonly", Phase: "result_retained", CreatedAt: "then", UpdatedAt: "now"}, nil
	}
	if out, err := method.Handle(t.Context(), request); err != nil || out.Status != "ok" || out.Code != "" {
		t.Fatal(out, err)
	}
}

func TestReplayOnlyReturnsTheFirstAnswerToTheSameRequest(t *testing.T) {
	service := &ledger{}
	call := acknowledge
	call.Replay = func(*wire.ChatOperationKey) bool { return true }
	method := call.Once(fence.New().Claim, "repeated", passed)(opened(t, service))
	req := envelope.Request{OperationID: "one", Body: []byte(body)}
	for range 2 {
		out, err := method.Handle(t.Context(), req)
		if err != nil || out.Status != "ok" || service.calls != 1 {
			t.Fatal(out, err, service.calls)
		}
		out.Status = "annotated"
	}
	req.Body = []byte(`{"operationId":"0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e91"}`)
	if out, err := method.Handle(t.Context(), req); err != nil || out.Status != "unknown" || service.calls != 1 {
		t.Fatal(out, err, service.calls)
	}
}
