package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	workspacepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/computerfixture"
)

func TestARouteWithoutItsPartsHasNoContract(t *testing.T) {
	served := fixedCalls(&executioncap.Capability{})
	if out, err := served.service.ListEntries(context.Background(), workspacesvc.ListEntriesQuery{}); out != nil || !reflect.DeepEqual(err, workspace.Unavailable()) {
		t.Fatal("list without an issuer", err)
	}
	if out, err := served.service.ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{}); out != nil || !reflect.DeepEqual(err, workspace.Unavailable()) {
		t.Fatal("catalogue without an issuer", err)
	}
	if (Calls{}).Authorize(context.Background(), nil) != "" {
		t.Fatal("authority without a route")
	}
}

// composed stands for the clock of a route that was built: the step of these
// routes refuses before it is read.
type composed struct {
	clock.Clock
}

func fixedCalls(route *executioncap.Capability) Calls {
	return Serve(workspacesvc.New(workspacesvc.Deps{
		Clock: composed{},
		Route: computerfixture.Route(func() (capabilityport.ReadRoute, error) { return route, nil }),
	}))
}

func TestSelectedServesTheRouteOfEachCall(t *testing.T) {
	var refusal error = authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	var current capabilityport.ReadRoute
	selections := 0
	selected := Serve(workspacesvc.New(workspacesvc.Deps{
		Clock: composed{},
		Route: computerfixture.Route(func() (capabilityport.ReadRoute, error) { selections++; return current, refusal }),
	}))
	registered := typed(opened(t))
	methods := selected.Methods(testPeer, registered, false)
	socket := selected.Methods(testPeer, registered, true)
	if len(methods) != 5 || len(socket) != 5 {
		t.Fatal("workspace methods", len(methods), len(socket))
	}
	for name, method := range socket {
		if !method.Shared || method.Concurrent {
			t.Fatal("socket read", name)
		}
	}
	for _, tc := range typedCalls() {
		before := selections
		method := methods[tc.name]
		request := envelope.Request{
			RequestID: "request",
			Body:      json.RawMessage(tc.body),
		}
		out, err := method.Handle(context.Background(), request)
		if selections != before+1 || err != nil || method.Shared || method.Concurrent || out == nil || out.Status != "unavailable" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatal(tc.name, out, err)
		}
		request.Body = json.RawMessage("{}")
		name := strings.TrimPrefix(tc.name, "computer.workspace.")
		if out, err := method.Handle(context.Background(), request); err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_"+name+"_request" || selections != before+1 {
			t.Fatal(tc.name, out, err)
		}
	}
	refusal = errors.New("unclassified")
	if out, err := methods["computer.workspace.list"].Handle(context.Background(), envelope.Request{
		RequestID: "request",
		Body:      json.RawMessage(listBody),
	}); out != nil || err != refusal {
		t.Fatal("unclassified selection", out, err)
	}
	refusal = nil
	current = &executioncap.Capability{}
	for _, tc := range typedCalls() {
		out, err := methods[tc.name].Handle(context.Background(), envelope.Request{
			RequestID: "request",
			Body:      json.RawMessage(tc.body),
		})
		var refusalBody struct {
			Code   string
			Source string
			Retry  string
		}
		if err != nil || out == nil || out.Status != "refused" || json.Unmarshal(out.Data, &refusalBody) != nil || refusalBody.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || refusalBody.Source != "authority-store" || refusalBody.Retry != "never" {
			t.Fatal("the call did not ask the selected route", tc.name, out, err)
		}
	}
}

// A read in this process passes the selection and the admission of the method.
func TestPeerReadsOnlyThroughTheCurrentRoute(t *testing.T) {
	unknown := false
	var unavailable error = &workspacepeer.Failure{
		Code:   "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		Source: "authority-store",
		Retry:  "never",
	}
	holder := executioncap.NewHolder(&sync.Mutex{}, uncertaintyDouble(func() bool { return unknown }))
	owner := workspacepeer.New(workspacesvc.New(workspacesvc.Deps{
		Clock: composed{},
		Route: holder,
	}))
	read := func() error {
		out, err := owner.Read(context.Background(), workspacepeer.ReadRequest{})
		if out != nil {
			t.Fatal(out)
		}
		return err
	}
	if err := read(); !reflect.DeepEqual(err, unavailable) {
		t.Fatal(err)
	}
	cause := errors.New("refresh refused")
	holder.Install(&executioncap.Capability{
		Clock:   composed{},
		Renewal: admissionDouble(func(context.Context) error { return cause }),
	})
	if err := read(); err != cause {
		t.Fatal(err)
	}
	unknown = true
	if err := read(); !reflect.DeepEqual(err, unavailable) {
		t.Fatal(err)
	}
}

// A slot serves its route's methods, and gives the log the check beside them.
func TestSocketAndDiagnosticAskTheSameService(t *testing.T) {
	asked := errors.New("this route was asked")
	reached := 0
	route := &executioncap.Capability{
		Clock:   composed{},
		Renewal: admissionDouble(func(context.Context) error { reached++; return asked }),
	}
	served := fixedCalls(route)
	methods := served.Methods(testPeer, Typed{Read: Read(opened(t))}, true)
	if len(methods) != 1 || !methods["computer.workspace.read"].Shared {
		t.Fatal("socket methods", methods)
	}
	if out, err := methods["computer.workspace.read"].Handle(context.Background(), envelope.Request{
		RequestID: "request",
		Body:      json.RawMessage(wholeBody),
	}); out != nil || !errors.Is(err, asked) {
		t.Fatal("the call did not ask the route", out, err)
	}
	_, _, _, body := readContractFixture(t)
	if binding := served.Authorize(context.Background(), asRead(body)); binding != "" || reached != 2 {
		t.Fatal("the check did not ask the route", binding, reached)
	}
}

type admissionDouble func(context.Context) error

func (d admissionDouble) BeforeAdmission(ctx context.Context) error {
	return d(ctx)
}

type uncertaintyDouble func() bool

func (d uncertaintyDouble) Unknown() bool {
	return d()
}
