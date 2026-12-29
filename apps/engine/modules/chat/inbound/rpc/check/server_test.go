package check

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	ledgerwire "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clock"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/lease"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"

	begins = `{"operationId":"` + one + `","test":"connection","unread":false,"appName":"Farol"}`
	key    = `{"operationId":"` + one + `"}`
	ended  = `{"operationId":"` + one + `","phase":"submitted","event":"CHATGPT_TASK_TIMEOUT","intentRefused":false,"notDispatched":false,"deltaCount":"2","observedCharacters":"9007199254740991"}`
	unsent = `{"operationId":"` + one + `","phase":"not_attempted","intentRefused":false,"notDispatched":false,"event":"CHATGPT_SUBMIT_UNAVAILABLE","deltaCount":"0","observedCharacters":"0"}`

	failed = "CHATGPT_TASK_JOURNAL_FAILED"
)

type silent struct{}

func (silent) Println(...any) {}

// attempts is the ledger as composition gives it to the owner.
type attempts struct{ ledger *ledger.Service }

func (a attempts) Shared(ctx context.Context) (operation.Record, bool, error) {
	read, err := a.ledger.Read(ctx, ledger.ReadQuery{})
	if err != nil {
		return operation.Record{}, false, err
	}
	return read.Record, read.Found, nil
}

func (a attempts) Prepare(ctx context.Context, id string) error {
	_, err := a.ledger.Prepare(ctx, ledger.PrepareCommand{Journal: operation.Journal{Attempt: id}, ID: id, Kind: operation.Readonly})
	return err
}

func (a attempts) Intent(ctx context.Context, id string) (bool, error) {
	got, err := a.ledger.Intent(ctx, ledger.IntentCommand{Journal: operation.Journal{Attempt: id}, ID: id})
	if err != nil {
		return false, err
	}
	return got.Granted, nil
}

func (a attempts) Retain(ctx context.Context, id string, intended bool, result operation.Result) (operation.Record, error) {
	got, err := a.ledger.Retain(ctx, ledger.RetainCommand{Journal: operation.Journal{Attempt: id}, ID: id, Result: result, BeforeDispatch: !intended})
	if err != nil {
		return operation.Record{}, err
	}
	return got.Record, nil
}

// connected is Computer's connection, or the cause that there is none.
type connected struct{ cause error }

func (c *connected) Current(context.Context) (peer.Connection, error) {
	return peer.Connection{App: "Farol"}, c.cause
}

// host drives the methods as the server does, over the real ledger of a
// temporary state directory. A second host over one directory is a restart.
type host struct {
	t       *testing.T
	ledger  *ledger.Service
	over    *connected
	methods map[string]envelope.Method
}

// served are the methods over checks, opened as boot does.
func served(t *testing.T, checks *service.Service) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(checks, ledgerwire.Message).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.CheckServiceBeginProcedure, chatv1connect.CheckServiceIntentProcedure, chatv1connect.CheckServiceFinishProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

func private(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	return directory
}

// started has recovered the attempts, as the desktop does. It answers what waits
// for delivery.
func started(t *testing.T, directory string) (host, []operation.Record) {
	t.Helper()
	records, err := operationrepo.New(directory)
	if err != nil {
		t.Fatal(err)
	}
	held, err := lease.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := ledger.New(ledger.Dependencies{SaveObservation: savedObservation, Gate: &sync.Mutex{}, Records: records, Lease: held, Clock: clock.System{}, Log: silent{}})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := owner.RecoverDeep(context.Background(), ledger.RecoverDeepCommand{})
	if err != nil {
		t.Fatal(err)
	}
	over := &connected{}
	checks, err := service.New(service.Dependencies{Gate: &sync.Mutex{}, Ledger: attempts{owner}, Connections: over})
	if err != nil {
		t.Fatal(err)
	}
	return host{t, owner, over, served(t, checks)}, waiting.Outstanding
}

func (h host) send(method, body string) *envelope.Outcome {
	h.t.Helper()
	out, err := h.methods[method].Handle(context.Background(), envelope.Request{OperationID: "operation", Body: json.RawMessage(body)})
	if err != nil {
		h.t.Fatal(method, err)
	}
	return out
}

// ok requires an answer that matches its closed shape, and decodes it.
func (h host) ok(method, body, shape string, into any) {
	h.t.Helper()
	out := h.send(method, body)
	if out.Status != "ok" {
		h.t.Fatal(method, out.Status, out.Code)
	}
	if err := wire.Validate(shape, out.Data); err != nil {
		h.t.Fatal(method, "answer", err, string(out.Data))
	}
	if err := json.Unmarshal(out.Data, into); err != nil {
		h.t.Fatal(err)
	}
}

func (h host) refused(method, body, status, code string) {
	h.t.Helper()
	if out := h.send(method, body); out.Status != status || out.Code != code || out.Data != nil {
		h.t.Fatal(method, out.Status, out.Code)
	}
}

func (h host) begun() (answer wire.ChatCheckBegun) {
	h.t.Helper()
	h.ok("chat.check.begin", begins, "ChatCheckBegun", &answer)
	return answer
}

func (h host) granted() bool {
	h.t.Helper()
	var answer wire.ChatCheckIntended
	h.ok("chat.check.intent", key, "ChatCheckIntended", &answer)
	return answer.Granted
}

func TestEveryMethodIsKnownAndRefusesAMalformedRequest(t *testing.T) {
	h, _ := started(t, private(t))
	if len(h.methods) != 3 {
		t.Fatal(len(h.methods))
	}
	for name, method := range h.methods {
		if !wire.KnownMethod(name) || !wire.RequiresOperationID(name) || method.Concurrent {
			t.Fatal(name)
		}
		h.refused(name, `{"other":1}`, "refused", "invalid_ingress_request")
		out, err := method.Handle(context.Background(), envelope.Request{Body: json.RawMessage(key)})
		if err != nil || out.Code != "invalid_ingress_request" {
			t.Fatal(name, out, err)
		}
	}
}

func TestAFailureKeepsItsKind(t *testing.T) {
	for kind, status := range map[failure.Kind]string{failure.Refused: "refused", failure.Unknown: "unknown", failure.Unavailable: "unknown"} {
		if out, err := refusal(failure.New(kind, "CODE")); err != nil || out.Status != status || out.Code != "CODE" {
			t.Error(kind, out, err)
		}
	}
	other := errors.New("anything")
	if out, err := refusal(other); out != nil || err != other {
		t.Error(out, err)
	}
}

// A caller that left permits no Send and changes nothing of the held check.
func TestACallerThatLeftWritesNothing(t *testing.T) {
	h, _ := started(t, private(t))
	ctx, leave := context.WithCancel(t.Context())
	leave()
	abandoned := func(method, body string) {
		t.Helper()
		out, err := h.methods[method].Handle(ctx, envelope.Request{OperationID: "operation", Body: json.RawMessage(body)})
		if err != nil || out.Status != "refused" || out.Code != failed {
			t.Fatal(method, out, err)
		}
	}
	abandoned("chat.check.begin", begins)
	h.begun()
	abandoned("chat.check.intent", key)
	if !h.granted() {
		t.Fatal("the intent was spent by a caller that left")
	}
	abandoned("chat.check.finish", ended)
	if held := h.finished(ended); held.Phase != "result_retained" {
		t.Fatal(held)
	}
}

func savedObservation(context.Context, peer.Observation) error { return nil }
