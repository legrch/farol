package container

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	custodycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/custody"
	documentcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/document"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	operationscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	ownercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	computerlaunchcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	custodyrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/custody"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	leaseclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/lease"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	computerprobepeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/probe"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	custodyrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/custody"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	"github.com/legrch/farol/apps/engine/modules/task/domain/config"
	tasklaunchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	taskprobepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	configrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/config"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/progress"
)

// operationsLog is the log of this launch's state directory, with the reading
// of process ends over it. A launch without one has a log that refuses every
// call and runs nothing.
func (a *storageArea) operationsLog(lifetime context.Context, ends peerport.ProcessEnds) *operationscap.Capability {
	parts := auditcap.Deps{
		Ends:        ends,
		Clock:       accessrepo.Clock{},
		Limits:      audit.Kept,
		Generation:  a.generation,
		Gate:        &sync.Mutex{},
		Interrupted: func() map[string]time.Time { return a.owned.computer().mutationStore.UnsettledWrites() },
	}
	_ = a.launch.State(func(directory string) error {
		parts.Repository = auditrepo.New(auditrepo.Folder(directory), audit.Kept, time.Now)
		return nil
	})
	return operationscap.New(lifetime, operationscap.Deps{
		Log:    auditcap.New(parts),
		Timers: systemclock.System{},
		Gate:   &sync.Mutex{},
		Now:    time.Now,
		Stored: parts.Repository != nil,
	})
}

// settingsArea wires the Settings mutation route of a profile qualified for
// mutation storage.
type settingsArea struct {
	lifetime  context.Context
	launch    computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config]
	peer      wire.Context
	stores    *storageArea
	computers *computerArea
	owned     *container

	writer *settingscap.Capability
	owners assembly.Lazy[*ownercap.Capability]
}

// selection is whose settled mutations the journal is read for.
func (a *settingsArea) selection() mutationrepo.SettledSelection {
	return mutationrepo.SettledSelection{
		OwnerID:    a.launch.OwnerID,
		ProfileID:  a.launch.Profile.ProfileID,
		ComputerID: a.launch.ComputerID,
	}
}

// readHistory reads the retained process history a fresh session starts over.
func (a *settingsArea) readHistory(ctx context.Context) (bool, error) {
	return a.owned.computer().mutationStore.FreshHistory(ctx, a.owned.fresh != nil, a.selection())
}

// mutations is the mutation owner over the journal and the native writer.
func (a *settingsArea) mutations() (*ownercap.Capability, error) {
	return a.owners.Get(func() (*ownercap.Capability, error) {
		return SettingsMutations(a.owned.computer().ingress.held, a.owned.computer().ingress.root, a.owned.computer().ingress.claimSet, capabilityport.MutationOwners{
			Repository: a.owned.computer().mutationStore,
			Native:     a.computers.files,
			Digester:   filesystemclient.Digester{},
		})
	})
}

// startDocument composes the one writer of the settings document in this state
// directory, which migrates it before the first command. A file that cannot be
// read does not fail the start: the writer answers why.
func (r *container) startDocument(ctx context.Context, area *settingsArea, directory string) error {
	// open: the file and the lease of a guarded edit.
	files, err := settingsrepo.Open(directory)
	if err != nil {
		return err
	}
	// The access store's lock makes this engine the only writer, and none of its
	// writes has begun.
	files.Sweep()
	leases, err := leaseclient.NewAdmission(directory, area.stores.buildID)
	if err != nil {
		return err
	}
	// wire: the writer over Task's readers. A first run names this computer.
	tasks := taskReaders()
	area.writer = settingscap.New(settingscap.Deps{
		Claude:      settingscap.NewClaude(area.launch.OwnerID, heldStore(r.computer().ingress.held), &atomic.Pointer[settingscap.Choices]{}),
		Documents:   files,
		Held:        files.Held(),
		Timers:      systemclock.System{},
		History:     r.computer().store,
		Stops:       r.computer().store,
		Tasks:       tasks,
		Leases:      leases,
		NewID:       func() string { return area.launch.ComputerID },
		Delivery:    area.launch.SettingsMutations,
		WithTimeout: context.WithTimeout,
		// An owed publication is made under the reservation, which the owner of
		// the authority takes once it is composed; before that it is refused.
		Hold:             func(ctx context.Context) func() { return r.computer().reserving.HoldSettled(ctx) },
		Now:              time.Now,
		HoldConfirmation: func(ctx context.Context) func() { return r.computer().reserving.HoldChange(ctx) },
		Codex:            computerprobepeer.Client{Task: taskprobepeer.New(codexCheck(directory))},
		CodexFiles:       filesystemclient.Codex{},
		Refusals:         r.computer().log,
		BuildID:          r.buildID,
		Publication:      func(ctx context.Context) (func(), string) { return r.computer().reserving.HoldPublication(ctx) },
		// A settled read of the settings waits for a change under way too.
		Changing: func() bool { return r.computer().reserving.Changing() },
	})
	// start: the reading, with what an older file needs.
	fresh := area.launch.Fresh()
	area.writer.Initialize(ctx, fresh)
	// connect: the authority of the approval the writer publishes.
	served := SettingsDocuments(r.computer().ingress.held, r.computer().ingress.root, r.computer().ingress.taskCurrentSource,
		func() { r.task().handoff.Wake() })
	area.writer.Attach(served)
	r.computer().slotSettings.Capability = area.writer
	// The settings' claim set is apart from the root's, which refuses everything once
	// the root is closed, while the settings are still written then.
	r.computer().settings, r.computer().settingsClaim = area.writer, invocation.Claims()
	// wire: the owner of the connector key, over that writer.
	return r.startCustody(area, directory)
}

// startCustody composes the one owner of the connector key. The key's folder is
// private beside the state directory, as the desktop laid it out; no request
// names it. Nothing is read or written here.
func (r *container) startCustody(area *settingsArea, directory string) error {
	keys, err := custodyrepo.Open(custodyrepo.Folder(directory))
	if err != nil {
		return err
	}
	r.computer().custody = custodycap.New(custodycap.Deps{
		Authority: &r.computer().reserving,
		Records:   area.writer,
		Display:   area.writer,
		Keys:      keys,
		Process:   &r.computer().starting,
		Left:      r.computer().tunnel.Left,
	})
	return nil
}

// readShell verifies the launch's trusted Shell support, or on Linux the host's
// own, and selects it; a launch without usable support selects no Shell.
func (a *settingsArea) readShell() (capabilityport.ShellSelection, domain.NativeRefusalReason) {
	computer := a.stores.computer
	host := shellclient.Host(a.launch.Shell, shellclient.Launch{
		ChildLaunchID:     a.launch.ChildLaunchID,
		Home:              a.launch.Home,
		SettingsMutations: a.launch.SettingsMutations,
	})
	return shellclient.Selection(a.lifetime, host, accessrepo.Clock{}, filesystemclient.ProtectedRoot(computer.Path, computer.Device, computer.Inode), envelope.ValidID)
}

// SettingsReads is the owner Settings listing over the parts a root holds when a
// call reads them.
func SettingsReads(root *publicationcap.Capability, browsing *browsecap.Capability) *browsesvc.Service {
	return browsesvc.New(browsesvc.Deps{
		Folders: browsing,
		Renew:   root.Refresh,
		Lease:   root.Approval,
	})
}

// Browsing is the reading of approved folders over the parts a root holds when a
// call reads them.
func Browsing(held accessrepo.Root, root *publicationcap.Capability) *browsecap.Capability {
	return browsecap.New(browsecap.Deps{
		Publication: root,
		Native:      func() clientport.Folders { return held.Native() },
		Clock:       held.Clock,
	})
}

// startSettings is the Settings step of the start: the mutation journal, the
// mutation owner and the Shell selection. External MCP and
// Settings share that journal, native owner, retained attempt map and retirement
// fence; no second executor opens.
func (r *container) startSettings(ctx context.Context, area *settingsArea) (err error) {
	// Each read of a large journal says that it moves, so that the desktop waits
	// for this start.
	defer progress.Report(ctx)()
	// open: the mutation journal.
	r.computer().mutationStore, err = mutationrepo.New(ctx, mutationrepo.RootOf(area.stores.computer))
	if err != nil {
		return err
	}
	// verify: what the journal retains, for a fresh session.
	r.computer().historicalProcessUnknown, err = area.readHistory(ctx)
	if err != nil {
		return err
	}
	// wire: the mutation owner.
	r.computer().mutations, err = area.mutations()
	if err != nil {
		return err
	}
	// verify: the profile roots, again.
	if err := r.checkRoots(); err != nil {
		return err
	}
	// connect: the connector reads both when it is called, never during start.
	r.computer().ingress.mutations = r.computer().mutations
	r.computer().ingress.processes, r.computer().shared.shellRefusal = area.readShell()
	// wire: that owner's one delivery of the pending edit, over the writer of the
	// state directory.
	return area.launch.State(func(string) error { return r.startDelivery(area) })
}

// startDelivery composes pending edit delivery over the mutation owner, for the
// folder commands and for retirement to freeze. A launch without that owner or
// without a state directory keeps the nil delivery, which cannot observe a result.
func (r *container) startDelivery(area *settingsArea) (err error) {
	r.computer().settingsDelivery, err = r.computer().mutations.Delivery(area.writer.Deliveries(
		settings.Scope{
			ProfileID: area.launch.Profile.ProfileID,
			OwnerID:   area.launch.OwnerID,
		}))
	return err
}

func (r *container) checkRoots() error {
	_, _, err := r.profile.Roots()
	return err
}

// openSettings opens the settings document when this start serves a state
// directory, its mutation route when the launch qualified one, and the folder
// commands over both.
func (r *container) openSettings(ctx context.Context, area *settingsArea) error {
	err := area.launch.State(func(directory string) error { return r.startDocument(ctx, area, directory) })
	if err != nil {
		return err
	}
	err = area.launch.Settings(func() error { return r.startSettings(ctx, area) })
	if err != nil {
		return err
	}
	// wire: the folder commands, the change of the authority and the connection.
	return area.launch.State(func(directory string) error { return r.startFolders(area, directory) })
}

// startFolders composes the folder commands of a launch that serves a settings
// document: its writer records them and the published approval serves their
// reads. The delivery owner reads retained outcomes.
func (r *container) startFolders(area *settingsArea, directory string) error {
	area.writer.BindShell(r.computer().shared.shellRefusal)
	owners := newAuthority(r, directory, area.writer)
	records, browser := area.writer, r.computer().ingress.browsing
	owners.folders = foldercap.New(foldercap.Deps{
		Records:     records,
		Roots:       folderrepo.Roots{},
		Browser:     browser,
		Connector:   r.computer().tunnel,
		Facts:       owners.launchFacts,
		BuildID:     r.buildID,
		Home:        area.launch.Home,
		Now:         time.Now,
		NewID:       profile.NewID,
		WithTimeout: context.WithTimeout,
		Slot:        r.computer().slot,
		Authority:   &r.computer().reserving,
	})
	owners.commands = foldersvc.New(foldersvc.Deps{
		Records: records,
		Edits:   r.computer().settingsDelivery,
		// The desktop's own journal of the edits it admitted before this core did.
		Journal:     folderrepo.New(directory),
		WithTimeout: context.WithTimeout,
	})
	area.launch.Model(func(build, home string) {
		target := config.Path(build, home, directory)
		r.task().modelRollback = modelsvc.New(configrepo.Open(target))
	})
	return r.startConnection(owners)
}

// SettingsDocuments serves the approval of the saved settings at a root, with
// what one publication carries for Task over source. published is told of each
// acknowledged publication.
func SettingsDocuments(held accessrepo.Root, root *publicationcap.Capability, source publicationpeer.Resolver, published func()) *documentcap.Capability {
	return documentcap.New(documentcap.Deps{
		Root:      root,
		Gate:      new(sync.Mutex),
		Tasks:     TaskCarrier(held.Identity().ProfileID, source),
		Published: published,
		NewID:     envelope.NewID,
		Now:       time.Now,
	})
}

// SettingsMutations composes the Settings mutation owner of a root over a
// qualified exclusive journal/native owner.
func SettingsMutations(held accessrepo.Root, root *publicationcap.Capability, claimSet *claimcap.Capability, writes capabilityport.MutationOwners) (*ownercap.Capability, error) {
	return WriteOwner(mutationcap.Deps{
		ID:        mutationcap.RootOf(root),
		Identity:  held.Identity,
		Renew:     root.Refresh,
		Authority: root.Approval,
		Clock:     held.Clock,
		Fallback:  accessrepo.Clock{},
		Writes:    writes,
	}, held.Claim, claimSet)
}

// SettingsCalls is the settings document, where this launch has its owner. claim spends
// an effect's operation ID in the document's own set.
func SettingsCalls(area *settingscap.Capability, spend func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { settingsrpc.New(area).Register(server) },
		Procedures: []string{
			computerv1connect.SettingsServiceChangeProcedure,
			computerv1connect.SettingsServicePublishProcedure,
			computerv1connect.SettingsServiceNextProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(area != nil, func() map[string]envelope.Method { return settingsrpc.Methods(opened, spend) })}
		},
	}
}

// CustodyCalls is the connector key, where this launch has its owner. Every answer carries what state reads; claim spends an effect's
// operation ID.
func CustodyCalls(keeper *custodycap.Capability, state func(context.Context) (*computerv1.SettingsState, error), spend func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { custodyrpc.New(keeper, state).Register(server) },
		Procedures: []string{
			computerv1connect.CustodyServiceConfigureProcedure,
			computerv1connect.CustodyServiceSettleProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(keeper != nil, func() map[string]envelope.Method { return custodyrpc.Methods(opened, spend) })}
		},
	}
}
