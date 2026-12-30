package container

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	computerdelivery "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	custodysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	startsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	computerlease "github.com/legrch/farol/apps/engine/modules/computer/infra/lease"
	probepeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/probe"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	custodyrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/custody"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	modelconfig "github.com/legrch/farol/apps/engine/modules/task/domain/config"
	probect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	configrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/config"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/progress"
)

func (a *storageArea) mutationRoot() mutationrepo.Root {
	return mutationrepo.Root{Path: a.computer.Path, Device: a.computer.Device, Inode: a.computer.Inode, OwnerUID: a.computer.OwnerUID}
}

// stage is the stage owner over the qualified profile; it holds no descriptor
// until a stage runs.
func (a *storageArea) stage() (*stageinfra.Owner, error) {
	return a.stageOwners.Get(func() (*stageinfra.Owner, error) { return stageinfra.New(a.owned.profile) })
}

// operationsLog is the log of this launch's state directory, with the reading
// of process ends over it. A launch without one has a log that refuses every
// call and runs nothing.
func (a *storageArea) operationsLog(lifetime context.Context, ends peer.ProcessEnds) *auditsvc.Lifetime {
	parts := auditsvc.Dependencies{Ends: ends, Clock: accessrepo.Clock{}, Limits: audit.Kept, Generation: a.generation, Gate: &sync.Mutex{},
		Interrupted: func() map[string]time.Time { return a.owned.computer().mutationStore.UnsettledWrites() }}
	_ = a.launch.State(func(directory string) error {
		parts.Repository = auditrepo.New(filepath.Join(directory, "operations"), audit.Kept, time.Now)
		return nil
	})
	return auditsvc.Open(lifetime, auditsvc.LifetimeDependencies{Log: auditsvc.New(parts), Timers: systemclock.System{}, Gate: &sync.Mutex{}})
}

// settingsArea wires the Settings mutation route of a profile qualified for
// mutation storage.
type settingsArea struct {
	lifetime  context.Context
	launch    launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]
	peer      wire.Context
	stores    *storageArea
	computers *computerArea
	owned     *container

	writer *settingssvc.Service
	owners assembly.Lazy[*writeOwner]
}

// selection is whose settled mutations the journal is read for.
func (a *settingsArea) selection() mutationrepo.SettledSelection {
	return mutationrepo.SettledSelection{OwnerID: a.launch.OwnerID, ProfileID: a.launch.Profile.ProfileID, ComputerID: a.launch.ComputerID}
}

// readHistory reads the retained process history a fresh session starts over.
func (a *settingsArea) readHistory(ctx context.Context) (bool, error) {
	return a.owned.computer().mutationStore.FreshHistory(ctx, a.owned.fresh != nil, a.selection())
}

// readBaseline reads whether the journal admits staging.
func (a *settingsArea) readBaseline(ctx context.Context) bool {
	return a.owned.computer().mutationStore.StagingBaseline(ctx, a.selection())
}

// mutations is the mutation owner over the journal and the native writer.
func (a *settingsArea) mutations() (*writeOwner, error) {
	return a.owners.Get(func() (*writeOwner, error) {
		return SettingsMutations(a.owned.computer().ingress.held, a.owned.computer().ingress.root, a.owned.computer().ingress.operations, computercapability.MutationOwners{Repository: a.owned.computer().mutationStore, Native: a.computers.files, Scratch: a.computers.files, Digester: filesystem.Digester{}})
	})
}

// configureSelfTest gives the self-test its baseline, stage owner and lifetime.
func (a *settingsArea) configureSelfTest(baseline bool) {
	selftestsvc.Bind(a.owned.computer().mutations.SelfTest, baseline, a.owned.computer().stageOwner, a.lifetime)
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
	leases, err := computerlease.NewAdmission(directory, area.stores.buildID)
	if err != nil {
		return err
	}
	// wire: the writer over Task's readers. A first run names this computer.
	tasks, models := taskReaders()
	area.writer = settingssvc.New(settingssvc.Dependencies{Documents: files, Held: files.Held(), Timers: systemclock.System{}, History: r.computer().store, Stops: r.computer().store, Tasks: tasks, Models: models, Leases: leases,
		NewID: func() string { return area.launch.ComputerID }, Delivery: area.launch.SettingsMutations, WithTimeout: context.WithTimeout,
		// An owed publication is made under the reservation, which the owner of
		// the authority takes once it is composed; before that it is refused.
		Hold: func(ctx context.Context) (func(), bool) { return r.computer().reserving.HoldSettled(ctx) }, Now: time.Now,
		Codex: probepeer.Codex{Task: probect.New(codexCheck(directory))}, CodexFiles: filesystem.Codex{}, Refusals: auditsvc.NewCodex(r.computer().log, time.Now),
		BuildID:     r.buildID,
		Publication: func(ctx context.Context) (func(), string) { return r.computer().reserving.HoldPublication(ctx) },
		// A settled read of the settings waits for a change under way too.
		Changing: r.computer().reserving.Changing})
	// start: the reading, with what an older file needs.
	fresh := area.launch.Fresh()
	if err := settingssvc.Initialize(ctx, area.writer, fresh); err != nil {
		return err
	}
	// connect: the authority of the approval the writer publishes.
	served := SettingsDocuments(r.computer().ingress.held, r.computer().ingress.root, r.computer().ingress.taskCurrentSource)
	served.Published = func() { r.task().handoff.Wake() }
	settingssvc.Attach(area.writer, served)
	r.computer().settings, r.computer().settingsClaim = area.writer, settingsrpc.Claims()
	// wire: the owner of the connector key, over that writer.
	return r.startCustody(area, directory)
}

// startCustody composes the one owner of the connector key. The key's folder is
// private beside the state directory, as the desktop laid it out; no request
// names it. Nothing is read or written here.
func (r *container) startCustody(area *settingsArea, directory string) error {
	keys, err := custodyrepo.Open(filepath.Join(filepath.Dir(directory), "farol-private", "secure-mcp-connector"))
	if err != nil {
		return err
	}
	r.computer().custody = custodysvc.New(custodysvc.Dependencies{
		Authority: &r.computer().reserving, Records: settingssvc.Credentials{Settings: area.writer}, Keys: keys,
		Process: startsvc.Process{Tunnel: r.currentTunnel().TunnelState, Starts: &r.computer().starting,
			Left: func(ctx context.Context) error { return r.computer().client.Left(ctx) }},
	})
	return nil
}

// Connect joins the backend's tunnel owner with this runtime before anything is
// served: the key's owner asks what the tunnel holds and the folder commands
// whether its client runs. The tunnel's owner asks the connection's.
func (r *container) Connect(tunnel *tunnelsvc.Service) {
	r.computer().tunnel = tunnel
	tunnelsvc.Judge(tunnel, r.computer().judge)
}

// readShell verifies the launch's trusted Shell support, or on Linux the host's
// own, and selects it; a launch without usable support selects no Shell.
func (a *settingsArea) readShell() (computercapability.ShellSelection, process.NativeRefusalReason) {
	computer := a.stores.computer
	host := shellinfra.Host(a.launch.Shell, shellinfra.Launch{ChildLaunchID: a.launch.ChildLaunchID, Home: a.launch.Home, SettingsMutations: a.launch.SettingsMutations})
	return shellinfra.Selection(a.lifetime, host, accessrepo.Clock{}, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode), envelope.ValidID)
}

// SettingsSource is the Settings authority over the parts a root holds now.
func SettingsSource(held rootinfra.Root, root *publication.Service) publication.Source {
	return publication.Source{Root: root, Native: held.Native()}
}

// SettingsReads is the owner Settings listing over the parts a root holds when a
// call reads them.
func SettingsReads(held rootinfra.Root, root *publication.Service) *browsesvc.Settings {
	return browsesvc.NewSettings(browsesvc.SettingsDependencies{Native: func() computerstore.Folders { return held.Native() }, Renew: publication.Attached(root), Clock: held.Clock,
		Lease: publication.CurrentAuthority(root, held.Native)})
}

// startSettings is the Settings step of the start: the mutation journal, the
// stage owner, the mutation owner and the Shell selection. External MCP and
// Settings share that journal, native owner, retained attempt map and retirement
// fence; no second executor opens.
func (r *container) startSettings(ctx context.Context, settings *settingsArea) (err error) {
	// Each read of a large journal says that it moves, so that the desktop waits
	// for this start.
	defer progress.Report(ctx)()
	// open: the mutation journal.
	r.computer().mutationStore, err = mutationrepo.New(ctx, settings.stores.mutationRoot())
	if err != nil {
		return err
	}
	// verify: what the journal retains, for a fresh session and for staging.
	r.computer().historicalProcessUnknown, err = settings.readHistory(ctx)
	if err != nil {
		return err
	}
	baseline := settings.readBaseline(ctx)
	// wire: the stage owner and the mutation owner.
	r.computer().stageOwner, err = settings.stores.stage()
	if err != nil {
		return err
	}
	r.computer().mutations, err = settings.mutations()
	if err != nil {
		return err
	}
	// start: the custody of the self-test.
	settings.configureSelfTest(baseline)
	// verify: the profile roots, again.
	if err := r.checkRoots(); err != nil {
		return err
	}
	// connect: the connector reads both when it is called, never during start.
	r.computer().ingress.mutations = r.computer().mutations
	r.computer().ingress.processes, r.computer().connector.shellRefusal = settings.readShell()
	return nil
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
// reads. Where the launch also has a mutation owner, that owner's one delivery
// takes their edit, and retirement freezes it; elsewhere an edit is refused
// before anything is saved.
func (r *container) startFolders(area *settingsArea, directory string) error {
	settingssvc.BindShell(area.writer, r.computer().connector.shellRefusal)
	published := publication.Folders{Root: r.computer().ingress.root}
	edits, err := computerdelivery.NewFolders(r.computer().mutations, settingssvc.Deliveries{Settings: area.writer,
		Scope: settings.Scope{ProfileID: area.launch.Profile.ProfileID, OwnerID: area.launch.OwnerID}}, published)
	if err != nil {
		return err
	}
	r.computer().settingsDelivery = edits.Delivery
	commands := foldersvc.New(foldersvc.Dependencies{
		Records: settingssvc.Folders{Settings: area.writer}, Roots: folderrepo.Roots{},
		Browser: browsesvc.Folders{Publication: published, Native: r.computer().ingress.native, Clock: r.computer().ingress.publicationClock}, Edits: edits,
		// The desktop's own journal of the edits it admitted before this core did.
		Journal:   folderrepo.Journal{Root: filepath.Join(directory, "workspace-mutations")},
		Connector: r.currentTunnel(), BuildID: r.buildID, Home: area.launch.Home, Now: time.Now,
		NewID: profile.NewID, WithTimeout: context.WithTimeout, Slot: r.computer().slot, Authority: &r.computer().reserving,
	})
	area.launch.Model(func(build, home string) {
		target := modelconfig.Path(build, home, directory)
		r.task().modelRollback = modelsvc.New(configrepo.Open(target))
	})
	return r.startConnection(newAuthority(r, directory, area.launch.Home, area.writer, commands))
}

// SettingsDocuments serves the approval of the saved settings at a root, with
// what one publication carries for Task over source.
func SettingsDocuments(held rootinfra.Root, root *publication.Service, source publicationpeer.Resolver) *publication.Documents {
	return publication.NewDocuments(publication.DocumentDependencies{Root: root, Gate: new(sync.Mutex),
		Tasks: TaskCarrier(held.Identity().ProfileID, source), NewID: envelope.NewID, Now: time.Now})
}

// SettingsMutations composes the Settings mutation owner of a root over a
// qualified exclusive journal/native owner.
func SettingsMutations(held rootinfra.Root, root *publication.Service, operations *claimcap.Capability, writes computercapability.MutationOwners) (*writeOwner, error) {
	if err := connectorrpc.Owned(root != nil); err != nil {
		return nil, err
	}
	return WriteOwner(mutationsvc.Root{ID: mutationsvc.RootOf(root), Identity: held.Identity, Renew: publication.Attached(root),
		Authority: publication.CurrentAuthority(root, held.Native), Clock: held.Clock, Fallback: accessrepo.Clock{}, Writes: writes}, held.Claim, operations)
}
