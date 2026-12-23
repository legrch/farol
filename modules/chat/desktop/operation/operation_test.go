package operation

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	ledger "github.com/legrch/farol/modules/chat/app/services/operation"
	"github.com/legrch/farol/modules/chat/domain/operation"
	"github.com/legrch/farol/modules/chat/infra/clock"
	"github.com/legrch/farol/modules/chat/infra/lease"
	operationrepo "github.com/legrch/farol/modules/chat/infra/repos/operation"
	"github.com/legrch/farol/transport/desktop"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"

	key = `{"operationId":"` + one + `"}`
	// A preview and its key in the journal of one deep test attempt.
	attempted  = `{"attempt":"` + one + `","operationId":"` + one + `","kind":"readonly"}`
	attemptKey = `{"attempt":"` + one + `","operationId":"` + one + `"}`
)

type silent struct{}

func (silent) Println(...any) {}

// host drives the methods as the server does, over the real repository and
// lease of a temporary state directory. A second host over one directory is a
// restart.
type host struct {
	t       *testing.T
	ledger  *ledger.Service
	methods map[string]desktop.Method
}

func serve(t *testing.T, directory string) host {
	t.Helper()
	repository, err := operationrepo.New(directory)
	if err != nil {
		t.Fatal(err)
	}
	held, err := lease.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	service, err := ledger.New(ledger.Dependencies{
		Gate: &sync.Mutex{}, Records: repository, Lease: held, Clock: clock.System{}, Log: silent{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return host{t, service, Methods(service)}
}

// preview and sent write the shared journal as the task owner does: in process.
func (h host) preview() {
	h.t.Helper()
	if _, err := h.ledger.Prepare(context.Background(), ledger.PrepareCommand{ID: one, Kind: operation.Readonly}); err != nil {
		h.t.Fatal(err)
	}
}

func (h host) sent() {
	h.t.Helper()
	if got, err := h.ledger.Intent(context.Background(), ledger.IntentCommand{ID: one}); err != nil || !got.Granted {
		h.t.Fatal(got, err)
	}
}

func private(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	return directory
}

// started is a host that recovered both kinds of journal, as the desktop does.
func started(t *testing.T, directory string) host {
	t.Helper()
	h := serve(t, directory)
	h.ok("chat.operation.recover", `{"deep":false,"fresh":false}`, "ChatOperationRecovered", &wire.ChatOperationRecovered{})
	h.ok("chat.operation.recover", `{"deep":true,"fresh":false}`, "ChatOperationRecovered", &wire.ChatOperationRecovered{})
	return h
}

// send carries the operation identity an effect needs and a read must not have.
func (h host) send(method, body string) *desktop.Outcome {
	h.t.Helper()
	identity := "operation"
	if method == "chat.operation.read" {
		identity = ""
	}
	out, err := h.methods[method].Handle(context.Background(), desktop.Request{OperationID: identity, Body: json.RawMessage(body)})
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

func (h host) refused(method, body, code string) {
	h.t.Helper()
	if out := h.send(method, body); out.Status != "refused" || out.Code != code || out.Data != nil {
		h.t.Fatal(method, out.Status, out.Code)
	}
}

func (h host) record(method, body string) (answer wire.ChatOperationRecord) {
	h.t.Helper()
	h.ok(method, body, "ChatOperationRecord", &answer)
	return answer
}

func (h host) intent(body string) (answer wire.ChatOperationIntent) {
	h.t.Helper()
	h.ok("chat.operation.intent", body, "ChatOperationIntent", &answer)
	return answer
}

func TestEveryMethodIsKnownAndRefusesAMalformedRequest(t *testing.T) {
	h := serve(t, private(t))
	if len(h.methods) != 6 {
		t.Fatal(len(h.methods))
	}
	for name, method := range h.methods {
		if !wire.KnownMethod(name) || method.Concurrent {
			t.Fatal(name)
		}
		h.refused(name, `{"other":1}`, "invalid_ingress_request")
		identity := ""
		if !wire.RequiresOperationID(name) {
			identity = "operation"
		}
		out, err := method.Handle(context.Background(), desktop.Request{OperationID: identity, Body: json.RawMessage(key)})
		if err != nil || out.Code != "invalid_ingress_request" {
			t.Fatal(name, out, err)
		}
	}
}
