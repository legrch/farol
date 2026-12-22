package connector

import (
	"context"
	"errors"
	"reflect"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/app/ports/store"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

func TestRouteRefusesMissingParts(t *testing.T) {
	if route, err := NewRoute(nil, nil, execution.Ceiling{}, nil, nil); route != nil || err == nil {
		t.Fatal("route without a workspace", err)
	}
	var missing *Route
	for _, route := range []*Route{missing, {}} {
		if out, err := route.Contract(context.Background(), peer.TaskBinding{}, authority.List); out != nil || err == nil {
			t.Fatal("contract without an issuer", err)
		}
		if out, err := route.Catalogue(context.Background(), peer.TaskBinding{}); out != nil || err == nil {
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
		var failure *workspacect.Failure
		if !errors.As(RouteFailure(authority.Fail(tc.code, tc.source)), &failure) || failure.Code != tc.code || failure.Source != tc.wantSource || failure.Retry != "never" {
			t.Fatal(tc, failure)
		}
	}
	withdrawn := RouteFailure(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner"))
	var failure, unavailable *workspacect.Failure
	if !errors.As(withdrawn, &failure) || !errors.As(workspacect.StoreUnavailable(), &unavailable) || *failure != *unavailable {
		t.Fatal("connector withdrawal", withdrawn)
	}
}

// The pre-admission join refuses before the issuer is reached, and a route
// over another workspace keeps the original unchanged.
func TestRouteAdmissionJoinsFirstAndOverCopies(t *testing.T) {
	cause := errors.New("refresh refused")
	route := &Route{BeforeAdmission: func(context.Context) error { return cause }}
	if lease, err := route.Admit(context.Background(), authority.List); lease != nil || err != cause {
		t.Fatal(err)
	}
	if lease, err := route.AdmitCatalogue(context.Background()); lease != nil || err != cause {
		t.Fatal(err)
	}
	native := routeWorkspace{}
	over := route.Over(native)
	if over == route || over.Workspace != native || route.Workspace != nil || over.BeforeAdmission == nil {
		t.Fatal("copy")
	}
}

type routeWorkspace struct{ store.Workspace }

func TestSelectedServesTheRouteOfEachCall(t *testing.T) {
	var refusal error = workspacect.StoreUnavailable()
	methods := Selected(wire.Context{}, func() (*Route, error) { return nil, refusal })
	if len(methods) != 6 || len((&Route{}).Methods(wire.Context{})) != 6 {
		t.Fatal("workspace methods", len(methods))
	}
	for name, method := range methods {
		out, err := method.Handle(context.Background(), desktop.Request{})
		if err != nil || method.Concurrent || out.Status != "unavailable" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatal(name, out, err)
		}
	}
	refusal = errors.New("unclassified")
	if out, err := methods["computer.workspace.list"].Handle(context.Background(), desktop.Request{}); out != nil || err != refusal {
		t.Fatal("unclassified selection", out, err)
	}
	refusal = nil
	methods = Selected(wire.Context{}, func() (*Route, error) { return &Route{}, nil })
	if out, err := methods["computer.workspace.list"].Handle(context.Background(), desktop.Request{Body: []byte("{")}); err != nil || out.Code != "invalid_list_request" {
		t.Fatal("selected route", out, err)
	}
}

func TestOwnedNeedsEveryOwner(t *testing.T) {
	if err := Owned(); err != nil {
		t.Fatal(err)
	}
	if err := Owned(true, true); err != nil {
		t.Fatal(err)
	}
	if err := Owned(true, false); !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
		t.Fatal(err)
	}
}

// An unknown root serves no route even while one is installed.
func TestUsableServesOnlyAKnownInstalledRoute(t *testing.T) {
	installed := &Route{}
	if out, err := Usable(false, installed); out != installed || err != nil {
		t.Fatal(out, err)
	}
	for name, call := range map[string]struct {
		unknown bool
		route   *Route
	}{"unknown": {true, installed}, "none": {false, nil}} {
		if out, err := Usable(call.unknown, call.route); out != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, out, err)
		}
	}
}
