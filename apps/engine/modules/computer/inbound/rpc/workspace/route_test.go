package workspace

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func TestARouteWithoutItsPartsHasNoContract(t *testing.T) {
	for _, route := range []Route{{}, RouteOf(&execution.Capability{})} {
		if out, err := route.Contract(context.Background(), authority.Binding{}, authority.List); out != nil || !reflect.DeepEqual(err, workspacedomain.Unavailable()) {
			t.Fatal("contract without an issuer", err)
		}
		if out, err := route.Catalogue(context.Background(), authority.Binding{}); out != nil || !reflect.DeepEqual(err, workspacedomain.Unavailable()) {
			t.Fatal("catalogue without an issuer", err)
		}
	}
}

func TestRouteFailureStaysInTheWorkspaceVocabulary(t *testing.T) {
	cause := errors.New("unclassified")
	if RouteFailure(cause) != cause {
		t.Fatal("unclassified failure was reclassified")
	}
	for _, tc := range []struct{ code, source, wantSource string }{
		{"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "approval-refresh", "authority-store"},
		{"AUTHORITY_EXPIRED", "task-grant", "task-grant"},
	} {
		var failure *workspacedomain.Failure
		if !errors.As(RouteFailure(authority.Fail(tc.code, tc.source)), &failure) || failure.Code != tc.code || failure.Source != tc.wantSource || failure.Retry != "never" {
			t.Fatal(tc, failure)
		}
	}
	withdrawn := RouteFailure(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner"))
	var failure, unavailable *workspacedomain.Failure
	if !errors.As(withdrawn, &failure) || !errors.As(workspacedomain.Unavailable(), &unavailable) || *failure != *unavailable {
		t.Fatal("connector withdrawal", withdrawn)
	}
}

// composed stands for the clock of a route that was built: the step of these
// routes refuses before it is read.
type composed struct{ port.Clock }

// asking is a typed call that only asks its factory.
func asking[Request any](resolve workspacect.Factory[Request], _ wire.Context) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, _ envelope.Request) (*envelope.Outcome, error) {
		var request Request
		_, err := resolve(ctx, request)
		return nil, err
	}}
}

func TestSelectedServesTheRouteOfEachCall(t *testing.T) {
	var refusal error = authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	typed := Typed{Read: asking[workspacect.ReadRequest], List: asking[workspacect.ListRequest], Search: asking[workspacect.SearchRequest],
		Catalogue: asking[workspacect.CatalogueRequest], Bootstrap: asking[workspacect.BootstrapRequest]}
	methods := Selected(wire.Context{}, typed, func() (*execution.Capability, error) { return nil, refusal })
	socket := (Route{}).Methods(wire.Context{}, typed)
	if len(methods) != 5 || len(socket) != 5 {
		t.Fatal("workspace methods", len(methods))
	}
	// A connector's socket runs its reads beside each other; the host pipe
	// serves them one at a time.
	for name, method := range socket {
		if !method.Shared || method.Concurrent {
			t.Fatal("socket read", name)
		}
	}
	for name, method := range methods {
		out, err := method.Handle(context.Background(), envelope.Request{})
		if err != nil || method.Shared || method.Concurrent || out.Status != "unavailable" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatal(name, out, err)
		}
	}
	refusal = errors.New("unclassified")
	if out, err := methods["computer.workspace.list"].Handle(context.Background(), envelope.Request{}); out != nil || err != refusal {
		t.Fatal("unclassified selection", out, err)
	}
	refusal = nil
	methods = Selected(wire.Context{}, typed, func() (*execution.Capability, error) { return &execution.Capability{}, nil })
	for _, name := range []string{"read", "list", "search", "catalogue", "bootstrap"} {
		var unavailable *workspacedomain.Failure
		if out, err := methods["computer.workspace."+name].Handle(context.Background(), envelope.Request{}); out != nil || !errors.As(err, &unavailable) || *unavailable != *workspacedomain.Unavailable().(*workspacedomain.Failure) {
			t.Fatal("the call did not ask the selected route", name, out, err)
		}
	}
}

// A read in this process passes the selection and the admission of the method.
func TestReadOverReadsOnlyOverTheSelectedRoute(t *testing.T) {
	unknown := false
	var unavailable error = &workspacect.Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Source: "authority-store", Retry: "never"}
	holder := execution.NewHolder(&sync.Mutex{}, func() bool { return unknown })
	read := func() error {
		out, err := ReadOver(holder.Selected)(context.Background(), workspacect.ReadRequest{})
		if out != nil {
			t.Fatal(out)
		}
		return err
	}
	if err := read(); !reflect.DeepEqual(err, unavailable) {
		t.Fatal(err)
	}
	cause := errors.New("refresh refused")
	holder.Install(&execution.Capability{Clock: composed{}, BeforeAdmission: func(context.Context) error { return cause }})
	if err := read(); err != cause {
		t.Fatal(err)
	}
	unknown = true
	if err := read(); !reflect.DeepEqual(err, unavailable) {
		t.Fatal(err)
	}
}

// A slot serves its route's methods, and gives the log the check beside them.
func TestSlotServesItsRoute(t *testing.T) {
	asked := errors.New("this route was asked")
	reached := 0
	route := &execution.Capability{Clock: composed{}, BeforeAdmission: func(context.Context) error { reached++; return asked }}
	methods, authorize := Slot(Typed{Read: asking[workspacect.ReadRequest]})(RouteOf(route), wire.Context{})
	if len(methods) != 1 || !methods["computer.workspace.read"].Shared {
		t.Fatal("socket methods", methods)
	}
	if out, err := methods["computer.workspace.read"].Handle(context.Background(), envelope.Request{}); out != nil || err != asked {
		t.Fatal("the call did not ask the route", out, err)
	}
	_, _, _, body := readContractFixture(t)
	if binding := authorize(context.Background(), asRead(body)); binding != "" || reached != 2 {
		t.Fatal("the check did not ask the route", binding, reached)
	}
}
