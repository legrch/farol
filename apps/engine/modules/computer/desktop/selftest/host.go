package selftest

import (
	"context"
	"maps"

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

// Host is one connector as the self-test reads it over a slot of type S, whose
// attachment is a P.
type Host[S any, P Attachment] interface {
	SlotPort(S) P
	// CheckMutationSlot confirms an execution is still the slot's live one and
	// SettingsCurrent refuses a publication without current Settings authority.
	CheckMutationSlot(context.Context, S, domain.Execution) error
	SettingsCurrent(context.Context, domain.Publication) error
	MutationConnector() *mutationsvc.Connector
	ProcessConnector() *processsvc.Connector
}

// Sessions selects the connector's current slot for one request.
type Sessions interface {
	SelfTestSlot(context.Context, session.SelfTestSlotQuery) (*session.SelfTestSlotResult, error)
}

// Root is what the composing root supplies; each function is read when called.
type Root[S any] struct {
	// Owner is the root's ledger owner as it is now, zero without one, and
	// Joined reports that it serves this root.
	Owner    func() Owner
	Joined   func() bool
	Identity func() selftestsvc.Owner
	// Launch is the trusted shell selection, nil when none was composed.
	Launch func() capability.ShellSelection
	Route  func(S) Route
	Bridge Bridge
}

// Join is the self-test over the slots of one connector of one root.
type Join[S session.SlotHandle, P Attachment] struct {
	Sessions Sessions
	Host     Host[S, P]
	Root     *Root[S]
}

// IdentityOf is the self-test owner identity of the root's publication
// identity, read when called.
func IdentityOf(identity func() repo.PublicationIdentity) func() selftestsvc.Owner {
	return func() selftestsvc.Owner {
		root := identity()
		return selftestsvc.Owner{OwnerID: root.OwnerID, ProfileID: root.ProfileID, ComputerID: root.ComputerID}
	}
}

// Beside adds the self-test methods to the connector's own host-pipe methods.
func (j Join[S, P]) Beside(methods map[string]desktop.Method) map[string]desktop.Method {
	maps.Copy(methods, j.Methods())
	return methods
}

// Over is the self-test over slot. Everything is read from the root when called;
// a connector without its root has only the slot, which refuses.
func (j Join[S, P]) Over(slot S) Connector {
	c := Connector{Slot: j.Host.SlotPort(slot)}
	root := j.Root
	if root == nil {
		return c
	}
	c.Owner, c.Joined, c.Identity = root.Owner, root.Joined, root.Identity
	c.Confirm = func(ctx context.Context, current domain.Execution) error {
		return j.Host.CheckMutationSlot(ctx, slot, current)
	}
	c.Authority = j.Host.SettingsCurrent
	c.Mutations, c.Processes = j.Host.MutationConnector, j.Host.ProcessConnector
	c.Launch = root.Launch
	c.Route = func() Route { return root.Route(slot) }
	c.Bridge = root.Bridge
	return c
}

// Methods are the six self-test methods over the connector's current slot,
// selected once per request.
func (j Join[S, P]) Methods() map[string]desktop.Method {
	return SelfTest{Slot: func(ctx context.Context) (*Slot, error) {
		out, err := j.Sessions.SelfTestSlot(ctx, session.SelfTestSlotQuery{})
		if err != nil {
			return nil, err
		}
		// The session service only ever hands out its own slots.
		return j.Over(out.Slot.(S)).Operations(), nil
	}}.Methods()
}

// Selectable is one slot's route as the workspace checks select over it.
type Selectable[R any] interface {
	Over(store.Workspace) R
	Contract(context.Context, peer.TaskBinding, authority.Capability) (*workspacect.Contract, error)
	Catalogue(context.Context, peer.TaskBinding) (*workspacect.Contract, error)
}

// Routes is each slot's route as RouteOver serves it, read from parts when
// that slot is asked.
func Routes[S any, R Selectable[R]](parts func(S) (store.Workspace, func() R)) func(S) Route {
	return func(slot S) Route { return RouteOver(parts(slot)) }
}

// RouteOver is a slot's route as it is now, over its native workspace. Each
// selection reads the route again and copies it with the check's own workspace.
func RouteOver[R Selectable[R]](native store.Workspace, selected func() R) Route {
	return Route{Native: native,
		Contract: func(ctx context.Context, workspace store.Workspace, binding peer.TaskBinding, kind authority.Capability) (*workspacect.Contract, error) {
			return selected().Over(workspace).Contract(ctx, binding, kind)
		},
		Catalogue: func(ctx context.Context, workspace store.Workspace, binding peer.TaskBinding) (*workspacect.Contract, error) {
			return selected().Over(workspace).Catalogue(ctx, binding)
		}}
}
