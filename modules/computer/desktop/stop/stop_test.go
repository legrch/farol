package stop

import (
	"context"
	"errors"
	"testing"

	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

// The cases of every file in this package were taken from the behavior of the
// trusted host-pipe methods before they left boot, and the expected bytes must
// not change. Each request goes through the registered handler of an Adapter
// over a fake Owner.
const (
	pipeOp = "11111111-1111-4111-8111-111111111111"
)

// hostPipeCase scripts one request. err is the failure the owner reports to the
// handler.
type hostPipeCase struct {
	name        string
	method      string
	operationID string
	body        string
	noOwner     bool
	err         error
	ledger      journal.StopLedger
	want        hostPipeWant
}

// hostPipeWant is the exact handler result: an outcome with its data bytes, an
// unchanged owner failure (passErr), or the store-unavailable failure.
type hostPipeWant struct {
	status, code, data string
	passErr            bool
	unavailable        bool
}

const (
	pipeInvalid      = "invalid_ingress_request"
	pipeStopRefused  = "computer_stop_refused"
	pipeStopPending  = "computer_stop_pending"
	pipeStopCapacity = "computer_stop_capacity"
)

// fakeOwner reports the scripted ledger or failure.
type fakeOwner struct{ c *hostPipeCase }

func (o *fakeOwner) Status(context.Context) (journal.StopLedger, error) {
	return o.c.ledger, o.c.err
}

// runHostPipeCase sends the case through the registered handler and checks its
// exact result.
func runHostPipeCase(t *testing.T, c hostPipeCase) {
	t.Helper()
	adapter := New(&fakeOwner{c: &c})
	if c.noOwner {
		adapter = New(nil)
	}
	method, ok := adapter.Methods()[c.method]
	if !ok {
		t.Fatalf("%s is not registered", c.method)
	}
	out, err := method.Handle(context.Background(), desktop.Request{OperationID: c.operationID, Body: []byte(c.body)})
	switch {
	case c.want.passErr:
		if out != nil || !errors.Is(err, c.err) {
			t.Fatalf("owner failure was not passed through unchanged: %#v %v", out, err)
		}
	case c.want.unavailable:
		var failure *workspacect.Failure
		if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatalf("expected the store-unavailable failure: %#v %v", out, err)
		}
	default:
		if err != nil || out == nil || out.Status != c.want.status || out.Code != c.want.code || string(out.Data) != c.want.data {
			t.Fatalf("wrong outcome: %#v %v", out, err)
		}
	}
}

// pipeInvalidCases are the ingress refusals every method shares: the wrong
// operation identity with a valid body, and bodies that are empty, truncated,
// not an object, carry a duplicate key or a field outside the closed shape.
// Each runs with and without an owner, so a refusal that survives a missing
// owner proves validation runs first.
func pipeInvalidCases(method string, requiresIdentity bool, validBody string, schemaInvalid ...string) []hostPipeCase {
	identity, wrongIdentity := "", pipeOp
	if requiresIdentity {
		identity, wrongIdentity = pipeOp, ""
	}
	var cases []hostPipeCase
	for _, noOwner := range []bool{false, true} {
		suffix := map[bool]string{false: "", true: "/no-owner"}[noOwner]
		add := func(name, op, body string) {
			cases = append(cases, hostPipeCase{name: name + suffix, method: method, operationID: op, body: body, noOwner: noOwner,
				want: hostPipeWant{status: "refused", code: pipeInvalid}})
		}
		add("wrong-identity", wrongIdentity, validBody)
		add("empty-body", identity, ``)
		add("truncated-json", identity, `{`)
		add("null-body", identity, `null`)
		add("array-body", identity, `[]`)
		add("unknown-field", identity, `{"unexpected":true}`)
		add("duplicate-key", identity, `{"unexpected":1,"unexpected":2}`)
		for i, body := range schemaInvalid {
			add("schema-invalid-"+string(rune('a'+i)), identity, body)
		}
	}
	return cases
}

// The desktop reads the ledger and can no longer change it.
func TestOnlyTheSerializedReadIsServed(t *testing.T) {
	methods := New(nil).Methods()
	method, ok := methods["computer.stop.status"]
	if len(methods) != 1 || !ok || method.Handle == nil || method.Concurrent {
		t.Fatalf("unexpected method set: %+v", methods)
	}
}

// A nil *OriginalStopOwner (boot holds one until composition assigns it) must
// not become a non-nil Owner: its methods would refuse as a stop, not report
// the store unavailable.
func TestForOwnerKeepsANilConcreteOwnerAbsent(t *testing.T) {
	var unset *connectorsvc.OriginalStopOwner
	var viaInterface Owner = unset
	if viaInterface == nil {
		t.Fatal("fixture: a typed nil pointer is a non-nil interface")
	}
	if ForOwner(unset).owner != nil {
		t.Fatal("a nil concrete owner was kept as a non-nil Owner")
	}
	out, err := ForOwner(unset).Methods()["computer.stop.status"].Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
	var failure *workspacect.Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
		t.Fatalf("the read reached a nil owner: %#v %v", out, err)
	}
}

func TestForOwnerServesAnAssignedConcreteOwner(t *testing.T) {
	owner := connectorsvc.NewOriginalStopOwner(nil, nil, nil, connectorsvc.StopScope{})
	if ForOwner(owner).owner == nil {
		t.Fatal("an assigned owner was dropped")
	}
	// An unconfigured owner refuses every operation as a Stop, not as an
	// unavailable store: the adapter reached it.
	out, err := ForOwner(owner).Methods()["computer.stop.status"].Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
	if err != nil || out == nil || out.Status != "refused" || out.Code != pipeStopRefused {
		t.Fatalf("the assigned owner was not consulted: %#v %v", out, err)
	}
}

func TestNilAdapterReportsTheStoreUnavailable(t *testing.T) {
	var adapter *Adapter
	out, err := adapter.Methods()["computer.stop.status"].Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
	var failure *workspacect.Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
		t.Fatalf("a nil adapter reached an owner: %#v %v", out, err)
	}
}
