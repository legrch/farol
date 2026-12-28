package execution

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestRouteRefusesMissingParts(t *testing.T) {
	if route, err := NewRoute(nil, nil, Ceiling{}, nil, nil); route != nil || err == nil {
		t.Fatal("route without a workspace", err)
	}
	if route, err := NewRoute(nil, nil, Ceiling{}, routeWorkspace{}, nil); route != nil || !reflect.DeepEqual(err, unavailable()) {
		t.Fatal("route without an issuer", err)
	}
	var missing *Route
	for _, route := range []*Route{missing, {}} {
		if out, err := route.Select(context.Background(), peer.TaskBinding{}, authority.List); out != nil || !reflect.DeepEqual(err, unavailable()) {
			t.Fatal("lease without an issuer", err)
		}
		if out, err := route.SelectCatalogue(context.Background(), peer.TaskBinding{}); out != nil || !reflect.DeepEqual(err, unavailable()) {
			t.Fatal("catalogue without an issuer", err)
		}
	}
}

func TestRouteRefusalNamesWhatAnOperationMayHear(t *testing.T) {
	cause := errors.New("unclassified")
	if RouteRefusal(cause) != cause || RouteRefusal(nil) != nil {
		t.Fatal("unclassified failure was reclassified")
	}
	for _, tc := range []struct{ code, source, wantSource string }{
		{"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "approval-refresh", "authority-store"},
		{"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner", "authority-store"},
		{"AUTHORITY_EXPIRED", "connector-owner", "connector-owner"},
		{"AUTHORITY_EXPIRED", "task-grant", "task-grant"},
	} {
		if err := RouteRefusal(authority.Fail(tc.code, tc.source)); !reflect.DeepEqual(err, error(authority.Fail(tc.code, tc.wantSource))) {
			t.Fatal(tc, err)
		}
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

// A refused admission lends no lease.
func TestLendRefusesWithItsAdmission(t *testing.T) {
	refusal := errors.New("refresh refused")
	route := &Route{BeforeAdmission: func(context.Context) error { return refusal }}
	if deadline, current, err := route.LendRead(context.Background()); err != refusal || current != nil || !deadline.IsZero() {
		t.Fatal("refused admission lent a lease", deadline, err)
	}
	if deadline, current, err := route.Lend(context.Background(), authority.Write); err != refusal || current != nil || !deadline.IsZero() {
		t.Fatal("refused admission lent a write lease", deadline, err)
	}
}

// A verification's refused admission is no lease: a typed nil is not nil.
func TestSessionAdmitsAVerificationOnTheRouteOfTheSlot(t *testing.T) {
	refusal := errors.New("refresh refused")
	joined := 0
	session := Session[*Route]{Route: func(r *Route) *Route { return r }}
	route := &Route{BeforeAdmission: func(context.Context) error { joined++; return refusal }}
	for _, catalogue := range []bool{false, true} {
		if lease, err := session.AdmitVerification(context.Background(), route, catalogue); lease != nil || err != refusal {
			t.Fatal("refused verification", lease, err)
		}
	}
	if joined != 2 {
		t.Fatal("joins", joined)
	}
}
