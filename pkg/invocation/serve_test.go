package invocation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

// A name that boot did not open has no method, and so is no capability.
func TestOnlyAnOpenedMethodIsServed(t *testing.T) {
	method := opened(t, &ledger{})
	served := map[string]Served{
		"opened": acknowledge.Effect(passed),
		"closed": acknowledge.Effect(passed),
	}
	if got := Opened(map[string]rpc.Method{
		"opened":   method,
		"unserved": method,
	}, served); len(got) != 1 || got["opened"].Handle == nil {
		t.Error(got)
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
	if out, err := method.Handle(t.Context(), envelope.Request{
		OperationID: "one",
		Body:        json.RawMessage(body),
	}); err != nil || out.Status != "ok" || told != 1 {
		t.Fatal(out, err, told)
	}
}

// A lane is of the call's own request, and the rest of the method stays.
func TestAMethodHasALaneOfItsOwn(t *testing.T) {
	server := connect.NewServer()
	computerv1connect.RegisterFolderServiceHandler(server, folders{})
	methods, err := rpc.Bind(server, Name, computerv1connect.FolderServiceCheckProcedure)
	if err != nil {
		t.Fatal(err)
	}
	checking := Call[wire.FolderCheckRequest, *computerv1.FolderAnswer]{
		Request:  "FolderCheckRequest",
		Response: "FolderAnswer",
		Ended:    func(*wire.FolderCheckRequest) error { return errEnded },
		Result:   func(*computerv1.FolderAnswer) (any, error) { return nil, errBroken },
	}
	served := checking.Effect(passed).Beside()
	method := served.Lane("folders")(methods["computer.folder.check"])
	if method.Lane != (envelope.Lane{
		Name: "folders",
		Body: "FolderCheckRequest",
	}) || !method.Concurrent || method.Handle == nil {
		t.Fatal(method.Lane, method.Concurrent)
	}
	if lane := served(methods["computer.folder.check"]).Lane; lane != (envelope.Lane{}) {
		t.Fatal("a lane that nobody asked for", lane)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a lane of a request that the wire does not know")
		}
	}()
	acknowledge.Read(passed).Lane("folders")(opened(t, &ledger{}))
}

// A method that settles is told of the end of its own connection, and no other is.
func TestAMethodThatSettlesKnowsTheEndOfItsConnection(t *testing.T) {
	service, ending := &ledger{}, make(chan struct{})
	method := opened(t, service)
	request := envelope.Request{
		Body:   json.RawMessage(body),
		Ending: ending,
	}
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
	request := envelope.Request{
		OperationID: "one",
		Body:        json.RawMessage(body),
	}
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

// A method that outlives its caller is begun after the caller has gone, and the
// connection still ends when it did.
func TestAMethodThatOutlivesItsCallerIsBegunWithoutIt(t *testing.T) {
	service := &ledger{}
	method := opened(t, service)
	request := envelope.Request{
		OperationID: "one",
		Body:        json.RawMessage(body),
	}
	gone, leave := context.WithCancel(t.Context())
	leave()
	served := acknowledge.Effect(passed).Outlives().Connected()(method)
	if out, err := served.Handle(gone, request); err != nil || out.Status != "ok" || service.calls != 1 {
		t.Fatal(out, err, service.calls)
	}
	if service.connection.Err() == nil {
		t.Fatal("the connection lost its end")
	}
}

// What is asked about an invalid request answers it, whether the kit or the
// method refused it, and is asked about no other.
func TestAnInvalidRequestMayHaveAnotherAnswer(t *testing.T) {
	other := &envelope.Outcome{
		Status: "refused",
		Code:   "other",
	}
	for name, row := range map[string]struct {
		body    string
		refused error
		instead *envelope.Outcome
		failed  error
		asked   int
		want    string
	}{
		"refused by the kit":    {body: `{}`, instead: other, asked: 1, want: "other"},
		"refused by the method": {body: body, refused: ErrRequest, instead: other, asked: 1, want: "other"},
		"the answer stays":      {body: `{}`, asked: 1, want: "invalid_ingress_request"},
		"a failure instead":     {body: `{}`, failed: errBroken, asked: 1},
		"admitted":              {body: body, instead: other},
		"another failure":       {body: body, refused: errEnded, instead: other},
	} {
		service := &ledger{}
		if row.refused != nil {
			service.answer = func() (*chatv1.OperationRecord, error) { return nil, row.refused }
		}
		asked := 0
		served := acknowledge.Effect(Refused).Invalid(func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			asked++
			return row.instead, row.failed
		})(opened(t, service))
		out, err := served.Handle(t.Context(), envelope.Request{
			OperationID: "one",
			Body:        json.RawMessage(row.body),
		})
		code := ""
		if out != nil {
			code = out.Code
		}
		// The method's own failure comes back as it is.
		failed := row.failed
		if errors.Is(row.refused, errEnded) {
			failed = errEnded
		}
		if asked != row.asked || code != row.want || !errors.Is(err, failed) {
			t.Error(name, asked, out, err)
		}
	}
}
