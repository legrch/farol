// Package computerroot_test runs the Computer root of one backend: its
// publication, read intents, connector, Settings mutations and self-test over
// one set of locks and one claim set. The module's owners are real. The Access
// Store, the native writer, the journals, the clock and the endpoint are
// doubles, so a test can fail or hold one step of theirs.
//
// The owners are bound by the functions that apps/engine/boot/container binds the
// product's root with. This file only holds the root's state, so that a test can
// replace a double or take a lock.
package computerroot_test

import (
	"cmp"
	"context"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"maps"
	"strconv"
	"sync"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/boot/container"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/tests/support/mapping"
)

// ComputerIngress is the root as these tests hold it: the four locks its owners
// share, the owners themselves and the parts a test replaces.
type ComputerIngress struct {
	effects            sync.Mutex   // serializes publication/admission IO, never current guards
	approvalProjection sync.RWMutex // joins acknowledged time-only Store changes with Settings
	mu                 sync.Mutex   // root state; the claim set's gate
	guard              struct {
		mu sync.Mutex // the activation fence
	}
	root                *publication.Service
	store               accessrepo.Held
	intents             *intentsvc.Service // read intents over the root's gates
	native              computerstore.Files
	clock               computerport.Clock
	peer                wire.Context
	ownerID, computerID string
	operations          *operationsvc.Service // claim set of this lifetime over mu
	route               *execution.Holder
	typed               workspacerpc.Typed // the calls of the typed contract
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *SettingsMutationIngress
	processes computercapability.ShellSelection
}

// shared is this root as its owners share it.
func (s *ComputerIngress) shared() rootinfra.Root {
	return rootinfra.Root{Effects: &s.effects, Fence: &s.guard.mu, State: &s.mu, Projection: &s.approvalProjection,
		Store: func() accessrepo.Held { return s.store }, Native: func() computerstore.Files { return s.native },
		Clock: s.publicationClock, Identity: s.publicationIdentity, Claim: s.claim}
}

func (s *ComputerIngress) claim(operation string) error {
	_, err := s.operations.Claim(context.Background(), operationsvc.ClaimCommand{OperationID: operation})
	return err
}

// publicationIdentity is the root identity a publication belongs to.
func (s *ComputerIngress) publicationIdentity() authority.PublicationIdentity {
	return authority.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
}

// publicationClock is the root's clock, or the Store's when none was
// selected.
func (s *ComputerIngress) publicationClock() computerport.Clock {
	return cmp.Or(s.clock, computerport.Clock(accessrepo.Clock{}))
}

// refreshCurrentApproval refreshes the attached renewal, or the owner's own
// publication when none is attached.
func (s *ComputerIngress) refreshCurrentApproval(ctx context.Context) error {
	_, err := s.root.Refresh(ctx, publication.RefreshCommand{Attached: true})
	return err
}

// freezeForRetirement joins the original publication/admission work under
// its existing effects gate. Closure is permanent even if withdrawal or later
// capture fails.
func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	if err := connectorrpc.Owned(s != nil); err != nil {
		return err
	}
	_, err := s.root.Freeze(ctx, publication.FreezeCommand{})
	return err
}

// lateEdits, lateCommands, lateScratch and lateJoined ask the mutation owner the
// root has when they are called.
func (s *ComputerIngress) lateEdits() mutationsvc.Writer {
	return s.mutations.owned().EditWriter(mutationsvc.RootOf(s.root))
}

func (s *ComputerIngress) lateCommands() processsvc.Writer {
	return s.mutations.owned().CommandWriter()
}

func (s *ComputerIngress) lateScratch() selftestsvc.Scratch { return s.mutations.owned().Scratch() }

func (s *ComputerIngress) lateJoined() bool {
	return s.mutations.owned().Joined(mutationsvc.RootOf(s.root))
}

func (s *ComputerIngress) lateShell() computercapability.ShellSelection { return s.processes }

func (s *ComputerIngress) selfTestOver(connector *container.Connector) func(*connectorSlot) selftestsvc.Connector {
	return container.ConnectorSelfTest(s.shared(), s.root, connector, s.lateScratch, s.lateJoined, s.lateShell)
}

func (s *ComputerIngress) selfTest(connector *container.Connector) func(context.Context) (*selftestsvc.Slot, error) {
	return selftestsvc.Selection(session.SelfTests(connector.Service), s.selfTestOver(connector))
}

func (s *ComputerIngress) Methods() map[string]envelope.Method {
	// The listing and the check are typed groups of their own, the check here with
	// the owner boot has not assigned yet.
	typed, err := invocation.Open(bind.Check(nil), bind.Browse(container.SettingsReads(s.shared(), s.root)))
	if err != nil {
		panic(err)
	}
	methods := container.ComputerMethods(s.shared(), s.route, s.typed)
	maps.Copy(methods, typed)
	return methods
}

// settingsMutations is the view of the mutation owner of computer; no computer
// has no root.
func settingsMutations(computer *ComputerIngress, writes computercapability.MutationOwners) (*SettingsMutationIngress, error) {
	root := computer
	if root == nil {
		root = &ComputerIngress{}
	}
	owner, err := container.SettingsMutations(root.shared(), root.root, root.operations, writes)
	if err != nil {
		return nil, err
	}
	return &SettingsMutationIngress{writeOwner: owner, Records: owner.Records, computer: computer, held: &owner.Root, dependencies: &owner.Writes, selftest: owner.SelfTest}, nil
}

func (s *ComputerIngress) settingsAuthority(ctx context.Context, requested wire.ComputerAuthorityPublication) (computercapability.CurrentOwnerApproval, error) {
	return container.SettingsSource(s.shared(), s.root).Approval(ctx, mapping.PublicationFromWire(requested))
}

// settingsReads is the listing as an owner in process asks it, with the request
// the desktop would send.
type settingsReads struct{ owner *browsesvc.Settings }

func (s *ComputerIngress) settingsReads() settingsReads {
	return settingsReads{container.SettingsReads(s.shared(), s.root)}
}

func (r settingsReads) List(ctx context.Context, in wire.ComputerSettingsListRequest) (*browsesvc.ListResult, error) {
	return r.owner.List(ctx, browsesvc.SettingsListQuery{Publication: mapping.PublicationFromWire(in.Publication),
		ListQuery: browsesvc.ListQuery{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath}})
}

// withdrawn is what one withdrawal left at this root, as a publication over it
// names it.
type withdrawn struct{ Fence, StoreRevision string }

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*withdrawn, error) {
	out, err := s.root.Deactivate(ctx, publication.DeactivateCommand{OperationID: operation})
	if err != nil {
		return nil, err
	}
	return &withdrawn{Fence: strconv.FormatUint(out.Fence, 10), StoreRevision: strconv.FormatUint(out.StoreRevision, 10)}, nil
}

// publishing is one publication of these tests, in the engine's own values.
type publishing struct {
	withdrawn
	SettingsRevision string
	Approval         authority.Approval
	Renewable        bool
}

// Publish publishes an approval at this root that carries nothing for Task,
// and answers with the receipt a window is shown.
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in publishing) (*wire.ComputerAuthorityPublication, error) {
	out, err := s.root.Publish(ctx, publication.PublishCommand{OperationID: operation, Prepare: func(ctx context.Context) (*publication.Prepared, error) {
		carried, err := container.TaskCarrier(s.peer.ProfileId, nil).Carry(ctx, nil, in.Approval)
		if err != nil {
			return nil, err
		}
		return &publication.Prepared{Approval: in.Approval, Task: carried, Fence: in.Fence, ExpectedRevision: in.StoreRevision,
			SettingsRevision: in.SettingsRevision, Renewable: in.Renewable}, nil
	}})
	if err != nil {
		return nil, err
	}
	receipt := mapping.PublicationToWire(out.Publication)
	return &receipt, nil
}
