package check

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// The cases of every file in this package were taken from the behavior of the
// trusted host-pipe methods before they left boot, and the expected bytes must
// not change. Each request goes through the registered handler of an Adapter
// over a fake Owner, which reports the scripted failure or entry. The methods
// are opened as boot does.
const (
	pipeOp      = "11111111-1111-4111-8111-111111111111"
	pipeParent  = "66666666-6666-4666-8666-666666666666"
	pipeCheckID = "77777777-7777-4777-8777-777777777777"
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
	entry       domain.Entry
	observed    *domain.Entry
	record      domain.AttachmentRecord
	prompt      string
	available   bool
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
	pipeInvalid         = "invalid_ingress_request"
	pipeCheckRefused    = "computer_connection_check_refused"
	pipeCheckUnknown    = "computer_connection_check_unknown"
	pipeCheckUnrecorded = "computer_connection_check_send_unrecorded"
)

// fakeOwner records what the handlers hand the owner and reports the scripted
// result.
type fakeOwner struct {
	c          *hostPipeCase
	claimedID  string
	claimedFP  string
	preparedID string
	prepared   connectorsvc.ConnectionCheckSelection
	steps      []step
}

type step struct {
	name string
	id   string
	send bool
}

func (o *fakeOwner) Claim(_ context.Context, id, fingerprint string) (domain.Entry, bool, error) {
	o.claimedID, o.claimedFP = id, fingerprint
	return o.c.entry, !o.c.notFirst, o.c.err
}

func (o *fakeOwner) Prepare(_ context.Context, id string, selected connectorsvc.ConnectionCheckSelection) (domain.Entry, string, error) {
	o.preparedID, o.prepared = id, selected
	return o.c.entry, o.c.prompt, o.c.err
}

func (o *fakeOwner) Arm(_ context.Context, id string) (domain.Entry, error) {
	o.steps = append(o.steps, step{name: "arm", id: id})
	return o.c.entry, o.c.err
}

func (o *fakeOwner) RetainSend(_ context.Context, id string, knownSend bool) (domain.Entry, error) {
	o.steps = append(o.steps, step{name: "retain", id: id, send: knownSend})
	return o.c.entry, o.c.err
}

func (o *fakeOwner) Confirm(_ context.Context, id string) (domain.Entry, domain.AttachmentRecord, error) {
	o.steps = append(o.steps, step{name: "confirm", id: id})
	return o.c.entry, o.c.record, o.c.err
}

func (o *fakeOwner) RefuseBeforeDispatch(_ context.Context, id string) (domain.Entry, error) {
	o.steps = append(o.steps, step{name: "refuse", id: id})
	return o.c.entry, o.c.err
}

func (o *fakeOwner) Observe(_ context.Context, id string) (domain.Entry, error) {
	o.steps = append(o.steps, step{name: "observe", id: id})
	return o.c.entry, o.c.err
}

func (o *fakeOwner) ReceiptAvailable(_ context.Context, id string) bool {
	o.steps = append(o.steps, step{name: "available", id: id})
	return o.c.available
}

// procedures are what boot opens.
var procedures = []string{computerv1connect.CheckServiceClaimProcedure, computerv1connect.CheckServicePrepareProcedure,
	computerv1connect.CheckServiceAdvanceProcedure, computerv1connect.CheckServiceObserveProcedure}

// methodsOf are the desktop methods of server.
func methodsOf(t *testing.T, server *Server) map[string]envelope.Method {
	t.Helper()
	registry := connect.NewServer()
	server.Register(registry)
	opened, err := rpc.Bind(registry, invocation.Name, procedures...)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

// runHostPipeCase sends the case through the registered handler and checks its
// exact result.
func runHostPipeCase(t *testing.T, c hostPipeCase) *fakeOwner {
	t.Helper()
	owner := &fakeOwner{c: &c}
	server := New(owner)
	if c.noOwner {
		server = New(nil)
	}
	method, ok := methodsOf(t, server)[c.method]
	if !ok {
		t.Fatalf("%s is not registered", c.method)
	}
	out, err := method.Handle(context.Background(), envelope.Request{OperationID: c.operationID, Body: []byte(c.body)})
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

func pipeCheckScope(checkID string) *domain.Scope {
	return &domain.Scope{Mode: domain.Status, ScopeDigest: pipeDigest("1"), PromptDigest: pipeDigest("2"), DocumentDigest: pipeDigest("e"), CheckID: checkID}
}

func pipeCheckEntry(phase domain.Phase, scope *domain.Scope) domain.Entry {
	return domain.Entry{Request: domain.Request{OperationID: pipeParent}, Phase: phase, Scope: scope}
}

func TestMethodsNameTheFourSerializedCheckOperations(t *testing.T) {
	methods := methodsOf(t, New(nil))
	if len(methods) != 4 {
		t.Fatalf("unexpected method set: %d", len(methods))
	}
	for _, name := range []string{"computer.check.claim", "computer.check.prepare", "computer.check.advance", "computer.check.observe"} {
		method, ok := methods[name]
		if !ok || method.Handle == nil || method.Concurrent || wire.RequiresOperationID(name) != (name != "computer.check.observe") {
			t.Fatalf("%s is not registered as a serialized method: %+v", name, method)
		}
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	owner := &fakeOwner{c: &hostPipeCase{}}
	methods := methodsOf(t, New(owner))
	gone, leave := context.WithCancel(t.Context())
	leave()
	for _, c := range []struct{ method, op, body string }{
		{"computer.check.claim", pipeOp, pipeCheckClaimBody(pipeOp)},
		{"computer.check.prepare", pipeOp, pipeCheckPrepareBody(pipeParent)},
		{"computer.check.advance", pipeOp, pipeCheckAdvanceBody(pipeParent, "dispatch")},
		{"computer.check.observe", "", `{"operationId":"` + pipeParent + `"}`},
	} {
		out, err := methods[c.method].Handle(gone, envelope.Request{OperationID: c.op, Body: []byte(c.body)})
		if out != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: %#v %v", c.method, out, err)
		}
	}
	if owner.claimedID != "" || owner.preparedID != "" || len(owner.steps) != 0 {
		t.Fatalf("an owner was reached: %+v", owner)
	}
}

// A nil *ConnectionCheckOwner (boot holds one until composition assigns it)
// must not become a non-nil Owner: its methods would refuse the check, not
// report the store unavailable.
func TestForOwnerKeepsANilConcreteOwnerAbsent(t *testing.T) {
	var unset *connectorsvc.ConnectionCheckOwner
	var viaInterface Owner = unset
	if viaInterface == nil {
		t.Fatal("fixture: a typed nil pointer is a non-nil interface")
	}
	if ForOwner(unset).owner != nil {
		t.Fatal("a nil concrete owner was kept as a non-nil Owner")
	}
	for _, c := range []struct{ method, op, body string }{
		{"computer.check.claim", pipeOp, pipeCheckClaimBody(pipeOp)},
		{"computer.check.prepare", pipeOp, pipeCheckPrepareBody(pipeParent)},
		{"computer.check.advance", pipeOp, pipeCheckAdvanceBody(pipeParent, "dispatch")},
		{"computer.check.observe", "", `{"operationId":"` + pipeParent + `"}`},
	} {
		out, err := methodsOf(t, ForOwner(unset))[c.method].Handle(context.Background(), envelope.Request{OperationID: c.op, Body: []byte(c.body)})
		var failure *workspacect.Failure
		if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatalf("%s reached a nil owner: %#v %v", c.method, out, err)
		}
	}
}

func TestForOwnerServesAnAssignedConcreteOwner(t *testing.T) {
	owner := connectorsvc.NewConnectionCheckOwner(nil, nil, nil, connectorsvc.ConnectionCheckScope{})
	if ForOwner(owner).owner == nil {
		t.Fatal("an assigned owner was dropped")
	}
	// An unconfigured owner refuses every operation as a check, not as an
	// unavailable store: the server reached it.
	out, err := methodsOf(t, ForOwner(owner))["computer.check.observe"].Handle(context.Background(),
		envelope.Request{Body: []byte(`{"operationId":"` + pipeParent + `"}`)})
	if err != nil || out == nil || out.Status != "refused" || out.Code != pipeCheckRefused {
		t.Fatalf("the assigned owner was not consulted: %#v %v", out, err)
	}
}

func TestNilServerReportsTheStoreUnavailable(t *testing.T) {
	var server *Server
	out, err := server.Observe(context.Background(), &computerv1.CheckObserveRequest{OperationId: pipeParent})
	var failure *workspacect.Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
		t.Fatalf("a nil server reached an owner: %#v %v", out, err)
	}
}
