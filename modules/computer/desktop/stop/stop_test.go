package stop

import (
	"context"
	"errors"
	"strings"
	"testing"

	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

// The cases of every file in this package were taken from the behavior of the
// trusted host-pipe methods before they left boot, and the expected bytes must
// not change. Each request goes through the registered handler of an Adapter
// over a fake Owner, which reports the scripted failure or the request's own
// identities.
const (
	pipeOp             = "11111111-1111-4111-8111-111111111111"
	pipeStopEffect     = "22222222-2222-4222-8222-222222222222"
	pipeSettingsEffect = "33333333-3333-4333-8333-333333333333"
	pipeCleanupEffect  = "44444444-4444-4444-8444-444444444444"
	pipeParent         = "66666666-6666-4666-8666-666666666666"
)

func pipeDigest(c string) string { return strings.Repeat(c, 64) }

// hostPipeCase scripts one request. err is the failure the owner reports to the
// handler.
type hostPipeCase struct {
	name        string
	method      string
	operationID string
	body        string
	noOwner     bool
	err         error
	notFirst    bool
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

// fakeOwner records what the handlers hand the owner and reports the scripted
// result: the decoded request's own identities and the host provenance a real
// owner would add.
type fakeOwner struct {
	c        *hostPipeCase
	begun    journal.StopRequest
	advanced []advanceCall
	refused  []string
}

type advanceCall struct {
	parentID string
	phase    journal.StopPhase
	closure  *journal.StopClosure
	plan     *journal.StopSettingsPlan
	settings *journal.StopSettingsReceipt
	cleanup  *journal.StopCleanupReceipt
}

func (o *fakeOwner) Status(context.Context) (journal.StopLedger, error) {
	return o.c.ledger, o.c.err
}

func (o *fakeOwner) Begin(_ context.Context, proposed journal.StopRequest) (journal.StopEntry, bool, error) {
	o.begun = proposed
	proposed.BackendGeneration, proposed.RuntimeID, proposed.BuildID = "backend-1", "runtime-1", pipeDigest("c")
	return journal.StopEntry{Request: proposed, Phase: journal.StopEffectIntent}, !o.c.notFirst, o.c.err
}

func (o *fakeOwner) Advance(_ context.Context, parentID string, phase journal.StopPhase, closure *journal.StopClosure,
	plan *journal.StopSettingsPlan, settings *journal.StopSettingsReceipt, cleanup *journal.StopCleanupReceipt) (journal.StopEntry, error) {
	o.advanced = append(o.advanced, advanceCall{parentID, phase, closure, plan, settings, cleanup})
	return journal.StopEntry{Request: journal.StopRequest{OperationID: parentID}, Phase: phase}, o.c.err
}

func (o *fakeOwner) RefuseBeforeStop(_ context.Context, parentID string) error {
	o.refused = append(o.refused, parentID)
	return o.c.err
}

// runHostPipeCase sends the case through the registered handler and checks its
// exact result.
func runHostPipeCase(t *testing.T, c hostPipeCase) *fakeOwner {
	t.Helper()
	owner := &fakeOwner{c: &c}
	adapter := New(owner)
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
	return owner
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

func TestMethodsNameTheFourSerializedStopOperations(t *testing.T) {
	methods := New(nil).Methods()
	if len(methods) != 4 {
		t.Fatalf("unexpected method set: %d", len(methods))
	}
	for _, name := range []string{"computer.stop.status", "computer.stop.admit", "computer.stop.advance", "computer.stop.refuse"} {
		if method, ok := methods[name]; !ok || method.Handle == nil || method.Concurrent {
			t.Fatalf("%s is not registered as a serialized method: %+v", name, method)
		}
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
	for _, c := range []struct{ method, op, body string }{
		{"computer.stop.status", "", `{}`},
		{"computer.stop.admit", pipeOp, pipeStopAdmitBody(pipeOp)},
		{"computer.stop.advance", pipeOp, pipeStopAdvanceBody(pipeParent, "cleanup_intent")},
		{"computer.stop.refuse", pipeOp, `{"parentOperationId":"` + pipeParent + `"}`},
	} {
		out, err := ForOwner(unset).Methods()[c.method].Handle(context.Background(), desktop.Request{OperationID: c.op, Body: []byte(c.body)})
		var failure *workspacect.Failure
		if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatalf("%s reached a nil owner: %#v %v", c.method, out, err)
		}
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
