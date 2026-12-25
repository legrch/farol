package connector

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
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

// asking is a typed call that only asks its factory.
func asking[Request any](resolve workspacect.Factory[Request], _ wire.Context) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, _ envelope.Request) (*envelope.Outcome, error) {
		var request Request
		_, err := resolve(ctx, request)
		return nil, err
	}}
}

func TestSelectedServesTheRouteOfEachCall(t *testing.T) {
	var refusal error = workspacect.StoreUnavailable()
	typed := Typed{Read: asking[workspacect.ReadRequest], List: asking[workspacect.ListRequest], Search: asking[workspacect.SearchRequest],
		Catalogue: asking[workspacect.CatalogueRequest], Bootstrap: asking[workspacect.BootstrapRequest]}
	methods := Selected(wire.Context{}, typed, func() (*Route, error) { return nil, refusal })
	socket := (&Route{}).Methods(wire.Context{}, typed)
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
	methods = Selected(wire.Context{}, typed, func() (*Route, error) { return &Route{}, nil })
	for _, name := range []string{"read", "list", "search", "catalogue", "bootstrap"} {
		var unavailable *workspacect.Failure
		if out, err := methods["computer.workspace."+name].Handle(context.Background(), envelope.Request{}); out != nil || !errors.As(err, &unavailable) || *unavailable != *workspacect.StoreUnavailable().(*workspacect.Failure) {
			t.Fatal("the call did not ask the selected route", name, out, err)
		}
	}
}

// The check beside the read asks this route, and there is none without one.
func TestReadAuthorizationAsksItsRoute(t *testing.T) {
	if method := (&Route{}).ReadAuthorization(Typed{}); method.Handle != nil {
		t.Fatal("an authorization nobody gave")
	}
	method := (&Route{}).ReadAuthorization(Typed{ReadAuthorization: func(resolve workspacect.Factory[workspacect.ReadRequest]) envelope.Method {
		return asking(resolve, wire.Context{})
	}})
	if out, err := method.Handle(context.Background(), envelope.Request{}); out != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
		t.Fatal(out, err)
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

// An unknown root serves no route even while one is installed. The route and the
// uncertainty are read under the root's state gate, so a poison and a selection
// are one serialized decision; Install runs with it already held.
func TestHolderServesOnlyAKnownInstalledRoute(t *testing.T) {
	var gate sync.Mutex
	unknown, held := false, false
	holder := NewHolder(&gate, func() bool {
		held = !gate.TryLock()
		return unknown
	})
	refused := func(step string) {
		t.Helper()
		if out, err := holder.Selected(); out != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(step, out, err)
		}
	}
	refused("none")
	first, second := &Route{}, &Route{}
	for _, installed := range []*Route{first, second} {
		gate.Lock()
		holder.Install(installed)
		kept := holder.route
		gate.Unlock()
		if out, err := holder.Selected(); out != installed || kept != installed || err != nil || !held {
			t.Fatal(out, err, held)
		}
	}
	unknown = true
	refused("unknown")
	if holder.route != second {
		t.Fatal("a refusal dropped the route")
	}
	// A selection waits while the gate is held, as during a commit.
	unknown = false
	gate.Lock()
	selected := make(chan *Route, 1)
	go func() {
		out, _ := holder.Selected()
		selected <- out
	}()
	select {
	case <-selected:
		t.Fatal("selected without the state gate")
	case <-time.After(50 * time.Millisecond):
	}
	holder.Install(first)
	gate.Unlock()
	if out := <-selected; out != first {
		t.Fatal("selection missed the committed route", out)
	}
}

// A read in this process passes the selection and the admission of the method.
func TestHolderReadsOnlyOverItsInstalledRoute(t *testing.T) {
	unknown := false
	holder := NewHolder(&sync.Mutex{}, func() bool { return unknown })
	read := func() error {
		out, err := holder.Read(context.Background(), workspacect.ReadRequest{})
		if out != nil {
			t.Fatal(out)
		}
		return err
	}
	if err := read(); !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
		t.Fatal(err)
	}
	cause := errors.New("refresh refused")
	holder.Install(&Route{Issuer: &execution.Service{}, BeforeAdmission: func(context.Context) error { return cause }})
	if err := read(); err != cause {
		t.Fatal(err)
	}
	unknown = true
	if err := read(); !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
		t.Fatal(err)
	}
}

func TestChatHostServesOnlyItsOwnRoot(t *testing.T) {
	peer := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	complete := ChatHost{Facade: true, Peer: peer, Owner: "owner"}
	if err := complete.Serves(peer, "owner"); err != nil {
		t.Fatal(err)
	}
	blind, foreign, stranger := complete, complete, complete
	blind.Facade, foreign.Peer.BackendGeneration, stranger.Owner = false, "other", "other"
	for name, host := range map[string]ChatHost{"facade": blind, "peer": foreign, "owner": stranger} {
		if err := host.Serves(peer, "owner"); !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, err)
		}
	}
}
