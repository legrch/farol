package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Boundary is what every self-test takes from outside the application, the same
// for each slot.
type Boundary struct {
	// Valid is the operation ID syntax.
	Valid func(string) bool
	// Gate gives a shell check a lock of its own.
	Gate func() Gate
	// Invalid and Unavailable are the refusals of a request and of the store.
	// They are the failures of two contracts, which this service only hands
	// on.
	Invalid, Unavailable func() error
	// Failure classifies one effect's error as a *mutation.SelfTestFailure.
	Failure func(error) error
}

// complete reports a boundary that can judge every request. Without one a
// Connector has no owners, so it refuses before any effect.
func (b Boundary) complete() bool {
	return b.Valid != nil && b.Gate != nil && b.Invalid != nil && b.Unavailable != nil && b.Failure != nil
}

// failure classifies err where there is a class for it.
func (b Boundary) failure(err error) error {
	if b.Failure == nil {
		return err
	}
	return b.Failure(err)
}

func (b Boundary) invalid() error {
	if b.Invalid == nil {
		return ErrUnavailable
	}
	return b.Invalid()
}

func (b Boundary) unavailable() error {
	if b.Unavailable == nil {
		return ErrUnavailable
	}
	return b.Unavailable()
}

func (b Boundary) valid(id string) bool { return b.Valid != nil && b.Valid(id) }

// Connector is the self-test over one connector slot of one root. Each
// function reads the root's state when called. A composition without a root
// sets only Boundary and Slot; that value refuses.
type Connector struct {
	Boundary
	// Scratch is the root's ledger owner as it is now, zero without one.
	Scratch func() Scratch
	// Joined reports that ledger owner serves this root.
	Joined func() bool
	// Identity is the root's identity.
	Identity func() Owner
	Slot     capability.SelfTestAttachment
	// Confirm confirms execution is still the slot's live one.
	Confirm func(context.Context, connector.Execution) error
	// Authority refuses a publication without current settings authority.
	Authority func(context.Context, connector.Publication) error
	// Files, Commands and Checks are the owners of the mutations, the commands
	// and the workspaces as they answer for this slot. Checks is read at each
	// check, so it is made over the slot's route as it is then.
	Files    capability.SelfTestFiles
	Commands capability.SelfTestCommands
	Checks   func() capability.SelfTestChecks
}

// origin is where a durable parent was selected: the connector incarnation
// and the publication it was selected under.
type origin struct {
	slot        capability.SelfTestAttachment
	publication connector.Publication
}

func (c Connector) scratch() Scratch {
	if c.Scratch == nil || !c.complete() {
		return Scratch{}
	}
	return c.Scratch()
}

func (c Connector) joined() bool { return c.complete() && c.Joined != nil && c.Joined() }

func (c Connector) present() bool { return c.Slot != nil && c.Slot.Present() }

func (c Connector) guarded(publication connector.Publication) bool {
	return c.present() && c.Slot.Guarded() && c.Slot.Publication() == publication
}

func (c Connector) confirm(ctx context.Context) error { return c.Confirm(ctx, c.Slot.Execution()) }

// opening wires one selection to the slot as it is now: its live check, the
// requested publication's settings authority, the repository and the slot's
// steps.
func (c Connector) opening(owner Scratch, workspace, operation string, publication connector.Publication) OpenExecutionCommand {
	repository, _ := owner.Repository.(repo.SelfTestRepository)
	return OpenExecutionCommand{OperationID: operation, Workspace: workspace, Generation: publication.Generation,
		Ready: c.joined() && c.guarded(publication),
		Owner: c.Identity(), Valid: c.Valid,
		Confirm:    c.confirm,
		Authority:  func(ctx context.Context) error { return c.Authority(ctx, publication) },
		Repository: repository, Steps: c.Steps(publication),
		Origin: origin{slot: c.Slot, publication: publication}, Invalid: c.invalid, Unavailable: c.unavailable}
}

// Open selects only the current already-qualified connector. It performs no
// journal write, approval renewal or native filesystem effect. The caller
// keeps the returned execution for its entire lifetime.
func (c Connector) Open(ctx context.Context, workspace, operation string, publication connector.Publication) (*Execution, error) {
	owner := c.scratch()
	if owner.Service == nil {
		return nil, c.unavailable()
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
func (c Connector) Select(ctx context.Context, workspace, operation string, publication connector.Publication) (*Execution, error) {
	owner := c.scratch()
	if owner.Service == nil {
		return nil, c.unavailable()
	}
	out, err := owner.Service.SelectConnector(ctx, SelectConnectorCommand{Open: c.opening(owner, workspace, operation, publication)})
	if err != nil {
		return nil, err
	}
	return out.Execution, nil
}

// Reserved returns only the parent this process's original reservation
// retained: a new selection never reconstructs the in-memory permit.
func (c Connector) Reserved(workspace, operation string, publication connector.Publication) (*Execution, error) {
	if !c.guarded(publication) {
		return nil, c.invalid()
	}
	owner := c.scratch()
	if owner.Service == nil {
		return nil, c.unavailable()
	}
	out, err := owner.Service.ReservedExecution(context.Background(), ReservedExecutionQuery{OperationID: operation, Workspace: workspace, Generation: publication.Generation,
		Origin: origin{slot: c.Slot, publication: publication}})
	if err != nil {
		return nil, c.unavailable()
	}
	return out.Execution, nil
}

// Markers lists the workspace's markers under the slot's read lease.
func (c Connector) Markers(ctx context.Context, workspace string) ([]repo.SelfTestMarkerHistoryEntry, error) {
	if !c.joined() || !c.present() {
		return nil, c.invalid()
	}
	owner := c.scratch()
	repository, _ := owner.Repository.(repo.SelfTestMarkerHistoryRepository)
	out, err := owner.Service.ListMarkers(ctx, ListMarkersQuery{Workspace: workspace, Repository: repository, Access: c.access()})
	if err != nil {
		return nil, err
	}
	return out.Entries, nil
}

// History lists the workspace's durable parents under the slot's read lease.
func (c Connector) History(ctx context.Context, workspace string) ([]repo.SelfTestHistoryEntry, error) {
	if !c.joined() || !c.present() {
		return nil, c.invalid()
	}
	owner := c.scratch()
	repository, _ := owner.Repository.(repo.SelfTestHistoryRepository)
	out, err := owner.Service.ListHistory(ctx, ListHistoryQuery{Workspace: workspace, Repository: repository, Access: c.access()})
	if err != nil {
		return nil, err
	}
	return out.Entries, nil
}

// Observe reads the durable parent of binding under the slot's read lease.
func (c Connector) Observe(ctx context.Context, binding mutation.SelfTestBinding) (Report, error) {
	if !c.joined() || !c.present() {
		return Report{Status: "unknown"}, c.invalid()
	}
	owner := c.scratch()
	repository, _ := owner.Repository.(repo.SelfTestRepository)
	out, err := owner.Service.ObserveParent(ctx, ObserveParentQuery{Binding: binding, Repository: repository, Access: c.access()})
	return out.Report, err
}

// access is the observations' access over the slot: the slot as it is now,
// its read lease and the root's identity.
func (c Connector) access() HistoryAccess {
	return HistoryAccess{Owner: c.Identity(),
		Confirm: c.confirm,
		Guard: func(ctx context.Context) (Disclosure, error) {
			observation, err := c.Files.Disclosure(ctx)
			if err != nil {
				return nil, err
			}
			return observation.WithMutationObservation, nil
		},
		Invalid: c.invalid, Unavailable: c.unavailable}
}

// Operations is the slot's self-test operations for the desktop methods.
func (c Connector) Operations() *Slot {
	return &Slot{Markers: c.Markers, History: c.History, Select: c.Select, Reserved: c.Reserved, Observe: c.Observe,
		MarkerRepository: func() repo.SelfTestMarkerRepository {
			repository, _ := c.scratch().Repository.(repo.SelfTestMarkerRepository)
			return repository
		},
		Owner: func() Owner {
			if c.Identity == nil {
				return Owner{}
			}
			return c.Identity()
		},
	}
}

// Selection selects, for each request, the operations of the slot that is
// current then. A slot is an S, and over is the self-test over one.
func Selection[S any](current func(context.Context) (S, error), over func(S) Connector) func(context.Context) (*Slot, error) {
	return func(ctx context.Context) (*Slot, error) {
		slot, err := current(ctx)
		if err != nil {
			return nil, err
		}
		return over(slot).Operations(), nil
	}
}

// IdentityOf is the self-test owner identity of the root's publication
// identity, read when called.
func IdentityOf(identity func() repo.PublicationIdentity) func() Owner {
	return func() Owner {
		root := identity()
		return Owner{OwnerID: root.OwnerID, ProfileID: root.ProfileID, ComputerID: root.ComputerID}
	}
}
