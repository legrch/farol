package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/envelope"
)

// Attachment is one connector slot with the three facts about its presence
// the self-test reads. Two values are equal exactly when they are the same
// connector incarnation.
type Attachment interface {
	capability.Slot
	// Present, Guarded and Attached report a slot at all, its publication
	// guard and its execution route.
	Present() bool
	Guarded() bool
	Attached() bool
}

// Route is the slot's execution route as the workspace checks use it.
type Route struct {
	Native store.Workspace
	// Contract and Catalogue select one check's contract over workspace.
	Contract  func(context.Context, store.Workspace, peer.TaskBinding, authority.Capability) (*workspacect.Contract, error)
	Catalogue func(context.Context, store.Workspace, peer.TaskBinding) (*workspacect.Contract, error)
}

// Connector is the self-test over one connector slot of one root. Each
// function reads the root's state when called. A composition without a root
// sets only Slot; that value refuses.
type Connector struct {
	// Owner is the root's ledger owner as it is now, zero without one.
	Owner func() Owner
	// Joined reports that ledger owner serves this root.
	Joined func() bool
	// Identity is the root's identity.
	Identity func() selftestsvc.Owner
	Slot     Attachment
	// Confirm confirms execution is still the slot's live one.
	Confirm func(context.Context, domain.Execution) error
	// Authority refuses a publication without current settings authority.
	Authority func(context.Context, domain.Publication) error
	Mutations func() *mutationsvc.Connector
	Processes func() *processsvc.Connector
	// Launch is the trusted shell selection, nil when none was composed.
	Launch func() capability.ShellSelection
	Route  func() Route
	Bridge Bridge
}

// origin is where a durable parent was selected: the connector incarnation
// and the publication it was selected under.
type origin struct {
	slot        Attachment
	publication domain.Publication
}

func (c Connector) owner() Owner {
	if c.Owner == nil {
		return Owner{}
	}
	return c.Owner()
}

func (c Connector) joined() bool { return c.Joined != nil && c.Joined() }

func (c Connector) present() bool { return c.Slot != nil && c.Slot.Present() }

func (c Connector) guarded(publication domain.Publication) bool {
	return c.present() && c.Slot.Guarded() && c.Slot.Publication() == publication
}

// opening wires one selection to the slot as it is now: its live check, the
// requested publication's settings authority, the repository and the slot's
// steps.
func (c Connector) opening(owner Owner, workspace, operation string, publication domain.Publication) selftestsvc.OpenExecutionCommand {
	repo, _ := owner.Repository.(repoport.SelfTestRepository)
	return selftestsvc.OpenExecutionCommand{OperationID: operation, Workspace: workspace, Generation: publication.Generation,
		Ready: c.joined() && c.guarded(publication),
		Owner: c.Identity(), Valid: envelope.ValidID,
		Confirm:    func(ctx context.Context) error { return c.Confirm(ctx, c.Slot.Execution()) },
		Authority:  func(ctx context.Context) error { return c.Authority(ctx, publication) },
		Repository: repo, Steps: c.Steps(publication),
		Origin: origin{slot: c.Slot, publication: publication}, Invalid: invalid, Unavailable: storeUnavailable}
}

// Open selects only the current already-qualified connector. It performs no
// journal write, approval renewal or native filesystem effect. The caller
// keeps the returned execution for its entire lifetime.
func (c Connector) Open(ctx context.Context, workspace, operation string, publication domain.Publication) (*selftestsvc.Execution, error) {
	owner := c.owner()
	if owner.Service == nil {
		return nil, storeUnavailable()
	}
	out, err := owner.Service.OpenExecution(ctx, c.opening(owner, workspace, operation, publication))
	if err != nil {
		return nil, err
	}
	return out.Execution, nil
}

// Select retains the original in-memory owner across duplicate calls through
// the service's bounded registry. It never turns a lost admission into a new
// execution.
func (c Connector) Select(ctx context.Context, workspace, operation string, publication domain.Publication) (*selftestsvc.Execution, error) {
	owner := c.owner()
	if owner.Service == nil {
		return nil, storeUnavailable()
	}
	out, err := owner.Service.SelectConnector(ctx, selftestsvc.SelectConnectorCommand{Open: c.opening(owner, workspace, operation, publication)})
	if err != nil {
		return nil, err
	}
	return out.Execution, nil
}

// Reserved returns only the parent this process's original reservation
// retained: a new selection never reconstructs the in-memory permit.
func (c Connector) Reserved(workspace, operation string, publication domain.Publication) (*selftestsvc.Execution, error) {
	if !c.guarded(publication) {
		return nil, invalid()
	}
	owner := c.owner()
	if owner.Service == nil {
		return nil, storeUnavailable()
	}
	out, err := owner.Service.ReservedExecution(context.Background(), selftestsvc.ReservedExecutionQuery{OperationID: operation, Workspace: workspace, Generation: publication.Generation,
		Origin: origin{slot: c.Slot, publication: publication}})
	if err != nil {
		return nil, storeUnavailable()
	}
	return out.Execution, nil
}

// Markers lists the workspace's markers under the slot's read lease.
func (c Connector) Markers(ctx context.Context, workspace string) ([]repoport.SelfTestMarkerHistoryEntry, error) {
	if !c.joined() || !c.present() {
		return nil, invalid()
	}
	owner := c.owner()
	repo, _ := owner.Repository.(repoport.SelfTestMarkerHistoryRepository)
	out, err := owner.Service.ListMarkers(ctx, selftestsvc.ListMarkersQuery{Workspace: workspace, Repository: repo, Access: c.access()})
	if err != nil {
		return nil, err
	}
	return out.Entries, nil
}

// History lists the workspace's durable parents under the slot's read lease.
func (c Connector) History(ctx context.Context, workspace string) ([]repoport.SelfTestHistoryEntry, error) {
	if !c.joined() || !c.present() {
		return nil, invalid()
	}
	owner := c.owner()
	repo, _ := owner.Repository.(repoport.SelfTestHistoryRepository)
	out, err := owner.Service.ListHistory(ctx, selftestsvc.ListHistoryQuery{Workspace: workspace, Repository: repo, Access: c.access()})
	if err != nil {
		return nil, err
	}
	return out.Entries, nil
}

// Observe reads the durable parent of binding under the slot's read lease.
func (c Connector) Observe(ctx context.Context, binding state.SelfTestBinding) (selftestsvc.Report, error) {
	if !c.joined() || !c.present() {
		return selftestsvc.Report{Status: "unknown"}, invalid()
	}
	owner := c.owner()
	repo, _ := owner.Repository.(repoport.SelfTestRepository)
	out, err := owner.Service.ObserveParent(ctx, selftestsvc.ObserveParentQuery{Binding: binding, Repository: repo, Access: c.access()})
	return out.Report, err
}

// access is the observations' access over the slot: the slot as it is now,
// its read lease and the root's identity.
func (c Connector) access() selftestsvc.HistoryAccess {
	return selftestsvc.HistoryAccess{Owner: c.Identity(),
		Confirm: func(ctx context.Context) error { return c.Confirm(ctx, c.Slot.Execution()) },
		Guard: func(ctx context.Context) (selftestsvc.Disclosure, error) {
			out, err := c.Mutations().Observation(ctx, mutationsvc.ObservationQuery{Slot: c.Slot})
			if err != nil {
				return nil, err
			}
			return out.Observation.WithMutationObservation, nil
		},
		Invalid: invalid, Unavailable: storeUnavailable}
}

// Operations is the slot's self-test operations for the desktop methods.
func (c Connector) Operations() *selftestsvc.Slot {
	return &selftestsvc.Slot{Markers: c.Markers, History: c.History, Select: c.Select, Reserved: c.Reserved, Observe: c.Observe,
		MarkerRepository: func() repoport.SelfTestMarkerRepository {
			repo, _ := c.owner().Repository.(repoport.SelfTestMarkerRepository)
			return repo
		},
		Owner: func() selftestsvc.Owner {
			if c.Identity == nil {
				return selftestsvc.Owner{}
			}
			return c.Identity()
		},
	}
}
