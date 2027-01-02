// Package computerroot_test runs the Computer root of one backend: its
// publication, read intents, connector and Settings mutations over one set of
// locks and one claim set. The module's owners are real. The Access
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
	"maps"
	"strconv"
	"sync"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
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
	root       *publicationcap.Capability
	store      accessrepo.Held
	intents    *intentsvc.Service // read intents over the root's gates
	native     clientport.Files
	clock      clock.Clock
	approvals  peerport.IntentClock
	peer       wire.Context
	ownerID    string
	computerID string
	operations *claimcap.Capability // claim set of this lifetime over mu
	claimLog   claimLog
	route      *executioncap.Holder
	typed      workspacerpc.Typed // the calls of the typed contract
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *SettingsMutationIngress
	processes capabilityport.ShellSelection
	// records, when set, is the ledger the connector's writer names in place of
	// the mutation owner's own.
	records writecap.Records
}

// shared is this root as its owners share it.
func (s *ComputerIngress) shared() accessrepo.Root {
	return accessrepo.Root{
		Effects:    &s.effects,
		Fence:      &s.guard.mu,
		State:      &s.mu,
		Projection: &s.approvalProjection,
		Store:      func() accessrepo.Held { return s.store },
		Native:     func() clientport.Files { return s.native },
		Clock:      s.publicationClock,
		Approvals:  s.approvalClock,
		Identity:   s.publicationIdentity,
		Claim:      s.claim,
	}
}

// claim is the claim function composition hands to the root's owners; it keeps
// what it claimed.
func (s *ComputerIngress) claim(operation string) error {
	err := s.operations.Claim(context.Background(), operation)
	if err == nil {
		s.claimLog.add(operation)
	}
	return err
}

// publicationIdentity is the root identity a publication belongs to.
func (s *ComputerIngress) publicationIdentity() authority.PublicationIdentity {
	return authority.PublicationIdentity{
		ProfileID:         s.peer.ProfileId,
		BackendGeneration: s.peer.BackendGeneration,
		OwnerID:           s.ownerID,
		ComputerID:        s.computerID,
	}
}

// publicationClock is the root's clock, or the Store's when none was
// selected.
func (s *ComputerIngress) publicationClock() clock.Clock {
	return cmp.Or(s.clock, clock.Clock(accessrepo.Clock{}))
}

// approvalClock is the clock of the account approvals, the system's when none
// was selected.
func (s *ComputerIngress) approvalClock() peerport.IntentClock {
	return cmp.Or(s.approvals, peerport.IntentClock(systemclock.System{}))
}

// refreshCurrentApproval refreshes the attached renewal, or the owner's own
// publication when none is attached.
func (s *ComputerIngress) refreshCurrentApproval(ctx context.Context) error {
	return s.root.Refresh(ctx)
}

// freezeForRetirement joins the original publication/admission work under
// its existing effects gate. Closure is permanent even if withdrawal or later
// capture fails.
func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	return s.root.Freeze(ctx)
}

// lateEdits and lateCommands ask the mutation owner the root has when they are
// called.
func (s *ComputerIngress) lateEdits() writecap.Writer {
	writer := s.mutations.owned().EditWriter(mutationcap.RootOf(s.root))
	if s.records != nil {
		writer.Records = s.records
	}
	return writer
}

func (s *ComputerIngress) lateCommands() commandcap.Writer {
	return s.mutations.owned().CommandWriter()
}

func (s *ComputerIngress) lateShell() capabilityport.ShellSelection { return s.processes }

func (s *ComputerIngress) Methods() map[string]envelope.Method {
	// The listing is a typed group of its own.
	typed, err := invocation.Open(container.BrowseCalls(container.SettingsReads(s.root, container.Browsing(s.shared(), s.root))))
	if err != nil {
		panic(err)
	}
	service := workspacesvc.New(workspacesvc.Deps{
		Clock: accessrepo.Clock{},
		Route: s.route.Selected,
	})
	methods := container.ComputerMethods(s.shared(), service, s.typed)
	maps.Copy(methods, typed)
	return methods
}

// settingsMutations is the view of the mutation owner of computer; no computer
// has no root.
func settingsMutations(computer *ComputerIngress, writes capabilityport.MutationOwners) (*SettingsMutationIngress, error) {
	root := computer
	if root == nil {
		root = &ComputerIngress{}
	}
	owner, err := container.SettingsMutations(root.shared(), root.root, root.operations, writes)
	if err != nil {
		return nil, err
	}
	return &SettingsMutationIngress{
		writeOwner:   owner,
		Capability:   owner.Capability,
		computer:     computer,
		held:         &owner.Deps,
		dependencies: &owner.Writes,
	}, nil
}

func (s *ComputerIngress) settingsAuthority(ctx context.Context, requested wire.ComputerAuthorityPublication) (capabilityport.CurrentOwnerApproval, error) {
	return s.root.Approval(ctx, mapping.PublicationFromWire(requested))
}

// settingsReads is the listing as an owner in process asks it, with the request
// the desktop would send.
type settingsReads struct {
	owner *browsesvc.Service
}

func (s *ComputerIngress) settingsReads() settingsReads {
	return settingsReads{container.SettingsReads(s.root, container.Browsing(s.shared(), s.root))}
}

func (r settingsReads) List(ctx context.Context, in wire.ComputerSettingsListRequest) (*browsesvc.ListResult, error) {
	return r.owner.List(ctx, browsesvc.ListCommand{
		Publication:  mapping.PublicationFromWire(in.Publication),
		WorkspaceID:  in.WorkspaceId,
		RelativePath: in.RelativePath,
	})
}

// withdrawn is what one withdrawal left at this root, as a publication over it
// names it.
type withdrawn struct {
	Fence         string
	StoreRevision string
}

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*withdrawn, error) {
	fence, revision, err := s.root.Deactivate(ctx, operation)
	if err != nil {
		return nil, err
	}
	return &withdrawn{
		Fence:         strconv.FormatUint(fence, 10),
		StoreRevision: strconv.FormatUint(revision, 10),
	}, nil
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
	prepare := func(ctx context.Context) (*publication.Prepared, error) {
		carried, err := container.TaskCarrier(s.peer.ProfileId, nil).Carry(ctx, peerport.CarryParams{
			Facts:    nil,
			Approval: in.Approval,
		})
		if err != nil {
			return nil, err
		}
		return &publication.Prepared{
			Approval:         in.Approval,
			Task:             carried,
			Fence:            in.Fence,
			ExpectedRevision: in.StoreRevision,
			SettingsRevision: in.SettingsRevision,
			Renewable:        in.Renewable,
		}, nil
	}
	out, err := s.root.Publish(ctx, capabilityport.DocumentPublishParams{
		Operation: operation,
		Prepare:   prepare,
	})
	if err != nil {
		return nil, err
	}
	receipt := mapping.PublicationToWire(out)
	return &receipt, nil
}

// ownChatHost is the Chat host of this root's own profile, backend and owner.
func (s *ComputerIngress) ownChatHost() intentsvc.ChatHost {
	id := s.publicationIdentity()
	return intentsvc.ChatHost{
		ProfileID:         id.ProfileID,
		BackendGeneration: id.BackendGeneration,
		Owner:             id.OwnerID,
	}
}
