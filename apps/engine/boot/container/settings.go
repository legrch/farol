package container

import (
	"context"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/custody"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/document"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	computerlaunch "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	custodyrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/custody"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/lease"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	probepeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/probe"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	custodyrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/custody"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	"github.com/legrch/farol/apps/engine/modules/task/domain/config"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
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
	"github.com/legrch/netgex/rpc"
)

// operationsLog is the log of this launch's state directory, with the reading
// of process ends over it. A launch without one has a log that refuses every
// call and runs nothing.
func (a *storageArea) operationsLog(lifetime context.Context, ends peer.ProcessEnds) *operations.Capability {
	parts := auditcap.Deps{Ends: ends, Clock: access.Clock{}, Limits: audit.Kept, Generation: a.generation, Gate: &sync.Mutex{},
		Interrupted: func() map[string]time.Time { return a.owned.computer().mutationStore.UnsettledWrites() }}
	_ = a.launch.State(func(directory string) error {
		parts.Repository = auditrepo.New(auditrepo.Folder(directory), audit.Kept, time.Now)
		return nil
	})
	return operations.New(lifetime, operations.Deps{Log: auditcap.New(parts), Timers: systemclock.System{}, Gate: &sync.Mutex{}, Now: time.Now,
		Stored: parts.Repository != nil})
}

// settingsArea wires the Settings mutation route of a profile qualified for
// mutation storage.
type settingsArea struct {
	lifetime  context.Context
	launch    computerlaunch.Launch[*tasklaunch.Read, *shell.Config]
	peer      wire.Context
	stores    *storageArea
	computers *computerArea
	owned     *container

	writer *settingscap.Capability
	owners assembly.Lazy[*owner.Capability]
}

// selection is whose settled mutations the journal is read for.
func (a *settingsArea) selection() mutationrepo.SettledSelection {
	return mutationrepo.SettledSelection{OwnerID: a.launch.OwnerID, ProfileID: a.launch.Profile.ProfileID, ComputerID: a.launch.ComputerID}
}

// readHistory reads the retained process history a fresh session starts over.
func (a *settingsArea) readHistory(ctx context.Context) (bool, error) {
	return a.owned.computer().mutationStore.FreshHistory(ctx, a.owned.fresh != nil, a.selection())
}

// mutations is the mutation owner over the journal and the native writer.
func (a *settingsArea) mutations() (*owner.Capability, error) {
	return a.owners.Get(func() (*owner.Capability, error) {
		return SettingsMutations(a.owned.computer().ingress.held, a.owned.computer().ingress.root, a.owned.computer().ingress.claimSet, capability.MutationOwners{Repository: a.owned.computer().mutationStore, Native: a.computers.files, Digester: filesystem.Digester{}})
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
	leases, err := lease.NewAdmission(directory, area.stores.buildID)
	if err != nil {
		return err
	}
	// wire: the writer over Task's readers. A first run names this computer.
	tasks, models := taskReaders()
	area.writer = settingscap.New(settingscap.Deps{Documents: files, Held: files.Held(), Timers: systemclock.System{}, History: r.computer().store, Stops: r.computer().store, Tasks: tasks, Models: models, Leases: leases,
		NewID: func() string { return area.launch.ComputerID }, Delivery: area.launch.SettingsMutations, WithTimeout: context.WithTimeout,
		// An owed publication is made under the reservation, which the owner of
		// the authority takes once it is composed; before that it is refused.
		Hold: func(ctx context.Context) (func(), bool) { return r.computer().reserving.HoldSettled(ctx) }, Now: time.Now,
		HoldConfirmation: func(ctx context.Context) (func(), bool) { return r.computer().reserving.HoldChange(ctx) },
		Codex:            probepeer.Client{Task: probe.New(codexCheck(directory))}, CodexFiles: filesystem.Codex{}, Refusals: r.computer().log,
		BuildID:     r.buildID,
		Publication: func(ctx context.Context) (func(), string) { return r.computer().reserving.HoldPublication(ctx) },
		// A settled read of the settings waits for a change under way too.
		Changing: func() bool { return r.computer().reserving.Changing() }})
	// start: the reading, with what an older file needs.
	fresh := area.launch.Fresh()
	area.writer.Initialize(ctx, fresh)
	// connect: the authority of the approval the writer publishes.
	served := SettingsDocuments(r.computer().ingress.held, r.computer().ingress.root, r.computer().ingress.taskCurrentSource,
		func() { r.task().handoff.Wake() })
	area.writer.Attach(served)
	r.computer().connector.confirmations.Capability = area.writer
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
	r.computer().custody = custody.New(custody.Deps{
		Authority: &r.computer().reserving, Records: area.writer, Display: area.writer, Keys: keys,
		Process: &r.computer().starting, Left: r.computer().tunnel.Left,
	})
	return nil
}

// readShell verifies the launch's trusted Shell support, or on Linux the host's
// own, and selects it; a launch without usable support selects no Shell.
func (a *settingsArea) readShell() (capability.ShellSelection, domain.NativeRefusalReason) {
	computer := a.stores.computer
	host := shell.Host(a.launch.Shell, shell.Launch{ChildLaunchID: a.launch.ChildLaunchID, Home: a.launch.Home, SettingsMutations: a.launch.SettingsMutations})
	return shell.Selection(a.lifetime, host, access.Clock{}, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode), envelope.ValidID)
}

// SettingsReads is the owner Settings listing over the parts a root holds when a
// call reads them.
func SettingsReads(held access.Root, root *publication.Capability, browsing *browsecap.Capability) *browse.Service {
	return browse.New(browse.Deps{Folders: browsing, Renew: root.Refresh,
		Lease: root.Approval})
}

// Browsing is the reading of approved folders over the parts a root holds when a
// call reads them.
func Browsing(held access.Root, root *publication.Capability) *browsecap.Capability {
	return browsecap.New(browsecap.Deps{Publication: root,
		Native: func() client.Folders { return held.Native() }, Clock: held.Clock})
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
	r.computer().ingress.processes, r.computer().connector.shellRefusal = area.readShell()
	// wire: that owner's one delivery of the pending edit, over the writer of the
	// state directory.
	return area.launch.State(func(string) error { return r.startDelivery(area) })
}

// startDelivery composes pending edit delivery over the mutation owner, for the
// folder commands and for retirement to freeze. A launch without that owner or
// without a state directory keeps the nil delivery, which takes no edit.
func (r *container) startDelivery(area *settingsArea) (err error) {
	r.computer().settingsDelivery, err = r.computer().mutations.Delivery(area.writer.Deliveries(
		settings.Scope{ProfileID: area.launch.Profile.ProfileID, OwnerID: area.launch.OwnerID}), r.computer().ingress.root)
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
// reads. The delivery the Settings step composed takes their edit; without one an
// edit is refused before anything is saved.
func (r *container) startFolders(area *settingsArea, directory string) error {
	area.writer.BindShell(r.computer().connector.shellRefusal)
	owners := newAuthority(r, directory, area.launch.Home, area.writer)
	records, browser := area.writer, r.computer().ingress.browsing
	owners.folders = foldercap.New(foldercap.Deps{
		Records: records, Roots: folderrepo.Roots{}, Browser: browser, Connector: r.computer().tunnel, Facts: owners.launchFacts,
		BuildID: r.buildID, Home: area.launch.Home, Now: time.Now, NewID: profile.NewID, WithTimeout: context.WithTimeout,
		Slot: r.computer().slot, Authority: &r.computer().reserving,
	})
	owners.commands = folder.New(folder.Deps{
		Records: records, Browser: browser, Edits: r.computer().settingsDelivery, Folders: owners.folders,
		// The desktop's own journal of the edits it admitted before this core did.
		Journal: folderrepo.New(directory),
		Facts:   owners.launchFacts, Enter: r.computer().desktopFacts.EnterEdit,
		Now: time.Now, NewID: profile.NewID, WithTimeout: context.WithTimeout,
	})
	area.launch.Model(func(build, home string) {
		target := config.Path(build, home, directory)
		r.task().modelRollback = model.New(configrepo.Open(target))
	})
	return r.startConnection(owners)
}

// SettingsDocuments serves the approval of the saved settings at a root, with
// what one publication carries for Task over source. published is told of each
// acknowledged publication.
func SettingsDocuments(held access.Root, root *publication.Capability, source publicationpeer.Resolver, published func()) *document.Capability {
	return document.New(document.Deps{Root: root, Gate: new(sync.Mutex),
		Tasks: TaskCarrier(held.Identity().ProfileID, source), Published: published, NewID: envelope.NewID, Now: time.Now})
}

// SettingsMutations composes the Settings mutation owner of a root over a
// qualified exclusive journal/native owner.
func SettingsMutations(held access.Root, root *publication.Capability, claimSet *claim.Capability, writes capability.MutationOwners) (*owner.Capability, error) {
	return WriteOwner(mutation.Deps{ID: mutation.RootOf(root), Identity: held.Identity, Renew: root.Refresh,
		Authority: root.Approval, Clock: held.Clock, Fallback: access.Clock{}, Writes: writes}, held.Claim, claimSet)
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
func CustodyCalls(keeper *custody.Capability, state func(context.Context) (*computerv1.SettingsState, error), spend func(string) error) invocation.Group {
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
