package selftest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/transport/desktop"
)

// handle is one session slot; its pointer is its identity.
type handle struct{ slot *slotFake }

func (h *handle) Binding() domain.Binding     { return h.slot.Binding() }
func (h *handle) Execution() domain.Execution { return h.slot.Execution() }

// joinHost records which slot each step of one connector was asked about.
type joinHost struct {
	calls  []string
	asked  *handle
	handle *handle
	err    error
}

func (h *joinHost) SlotPort(s *handle) *slotFake { return s.slot }
func (h *joinHost) CheckMutationSlot(_ context.Context, s *handle, current domain.Execution) error {
	h.asked = s
	h.calls = append(h.calls, "confirm "+current.TaskEpoch)
	return nil
}
func (h *joinHost) SettingsCurrent(_ context.Context, p domain.Publication) error {
	h.calls = append(h.calls, "authority "+p.Generation)
	return nil
}
func (h *joinHost) MutationConnector() *mutationsvc.Connector {
	h.calls = append(h.calls, "mutations")
	return nil
}
func (h *joinHost) ProcessConnector() *processsvc.Connector {
	h.calls = append(h.calls, "processes")
	return nil
}
func (h *joinHost) SelfTestSlot(context.Context, session.SelfTestSlotQuery) (*session.SelfTestSlotResult, error) {
	h.calls = append(h.calls, "slot")
	if h.err != nil {
		return nil, h.err
	}
	return &session.SelfTestSlotResult{Slot: h.handle}, nil
}

func joinRoot(routed *[]*handle) *Root[*handle] {
	return &Root[*handle]{
		Owner:    func() Owner { return Owner{Identity: selftestsvc.Owner{OwnerID: "ledger"}} },
		Joined:   func() bool { return true },
		Identity: func() selftestsvc.Owner { return selftestsvc.Owner{OwnerID: "root"} },
		Launch:   func() capability.ShellSelection { return nil },
		Route: func(s *handle) Route {
			*routed = append(*routed, s)
			return Route{}
		},
		Bridge: Bridge{Failure: func(error) error { return nil }},
	}
}

func TestJoinOverReadsTheRootAndTheNamedSlot(t *testing.T) {
	selected := &handle{guardedSlot()}
	host, routed := &joinHost{handle: selected}, []*handle{}
	c := Join[*handle, *slotFake]{Sessions: host, Host: host, Root: joinRoot(&routed)}.Over(selected)
	if c.Slot != Attachment(selected.slot) || c.owner().Identity.OwnerID != "ledger" || !c.joined() || c.Identity().OwnerID != "root" || c.Launch() != nil || c.Bridge.Failure == nil {
		t.Fatal("join", c)
	}
	if c.Confirm(context.Background(), domain.Execution{TaskEpoch: "7"}) != nil || host.asked != selected ||
		c.Authority(context.Background(), domain.Publication{Generation: "3"}) != nil {
		t.Fatal("confirm and authority")
	}
	c.Mutations()
	c.Processes()
	c.Route()
	if !slices.Equal(host.calls, []string{"confirm 7", "authority 3", "mutations", "processes"}) || len(routed) != 1 || routed[0] != selected {
		t.Fatal("calls", host.calls, routed)
	}
}

// A connector without its root keeps only the slot, which refuses.
func TestJoinWithoutARootHasOnlyTheSlot(t *testing.T) {
	selected := &handle{guardedSlot()}
	host := &joinHost{handle: selected}
	c := Join[*handle, *slotFake]{Sessions: host, Host: host}.Over(selected)
	if c.Slot != Attachment(selected.slot) || c.Owner != nil || c.Joined != nil || c.Identity != nil || c.Confirm != nil || c.Route != nil {
		t.Fatal("rootless join", c)
	}
	if out, err := c.Open(context.Background(), "work", "op", selected.slot.publication); out != nil || !unavailableFailure(err) {
		t.Fatal("rootless open", out, err)
	}
	if out, err := c.Markers(context.Background(), "work"); out != nil || !invalidFailure(err) {
		t.Fatal("rootless markers", out, err)
	}
}

func TestJoinMethodsSelectTheCurrentSlotOncePerRequest(t *testing.T) {
	host, routed := &joinHost{handle: &handle{guardedSlot()}, err: errors.New("no slot")}, []*handle{}
	methods := Join[*handle, *slotFake]{Sessions: host, Host: host, Root: joinRoot(&routed)}.Methods()
	if len(methods) != 6 || len(host.calls) != 0 {
		t.Fatal("methods", len(methods), host.calls)
	}
	request := desktop.Request{Body: []byte(`{"workspaceId":"work"}`)}
	if _, err := methods["computer.selftest.history"].Handle(context.Background(), request); !slices.Equal(host.calls, []string{"slot"}) {
		t.Fatal("selection", host.calls, err)
	}
}

// routeFake is one slot route over a workspace.
type routeFake struct {
	native store.Workspace
	calls  *[]string
}

type namedWorkspace struct {
	store.Workspace
	name string
}

func (r *routeFake) Over(native store.Workspace) *routeFake { return &routeFake{native, r.calls} }
func (r *routeFake) Contract(_ context.Context, b peer.TaskBinding, kind authority.Capability) (*workspacect.Contract, error) {
	*r.calls = append(*r.calls, "contract "+r.native.(namedWorkspace).name+" "+b.TurnID+" "+string(kind))
	return nil, nil
}
func (r *routeFake) Catalogue(_ context.Context, b peer.TaskBinding) (*workspacect.Contract, error) {
	*r.calls = append(*r.calls, "catalogue "+r.native.(namedWorkspace).name+" "+b.TurnID)
	return nil, nil
}

func TestRouteOverSelectsTheRouteOfTheMomentOverTheChecksWorkspace(t *testing.T) {
	calls, selections := []string{}, 0
	original := namedWorkspace{name: "original"}
	route := RouteOver(original, func() *routeFake {
		selections++
		return &routeFake{original, &calls}
	})
	if route.Native != store.Workspace(original) || selections != 0 {
		t.Fatal("native", route.Native, selections)
	}
	binding := peer.TaskBinding{TurnID: "turn"}
	_, _ = route.Contract(context.Background(), namedWorkspace{name: "check"}, binding, authority.Read)
	_, _ = route.Catalogue(context.Background(), namedWorkspace{name: "scan"}, binding)
	if selections != 2 || !slices.Equal(calls, []string{"contract check turn " + string(authority.Read), "catalogue scan turn"}) {
		t.Fatal(selections, calls)
	}
}

func TestIdentityOfReadsTheRootWhenCalled(t *testing.T) {
	owner := "early"
	identity := IdentityOf(func() repo.PublicationIdentity {
		return repo.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: owner, ComputerID: "computer"}
	})
	owner = "owner"
	if got := identity(); got != (selftestsvc.Owner{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}) {
		t.Fatal(got)
	}
}

func TestJoinBesideKeepsTheConnectorsMethods(t *testing.T) {
	host := &joinHost{handle: &handle{guardedSlot()}}
	methods := Join[*handle, *slotFake]{Sessions: host, Host: host}.Beside(map[string]desktop.Method{"connector": {}})
	if _, kept := methods["connector"]; !kept || len(methods) != 7 {
		t.Fatal(methods)
	}
}

func TestRoutesReadTheSlotAskedFor(t *testing.T) {
	asked := []string{}
	routes := Routes(func(slot string) (store.Workspace, func() *routeFake) {
		asked = append(asked, slot)
		return namedWorkspace{name: slot}, func() *routeFake { return &routeFake{} }
	})
	if len(asked) != 0 || routes("first").Native != store.Workspace(namedWorkspace{name: "first"}) || !slices.Equal(asked, []string{"first"}) {
		t.Fatal(asked)
	}
}
