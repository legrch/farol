package container

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	hostsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	startsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	"github.com/legrch/farol/pkg/profile"

	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	custodysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	deliverysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/command/launch"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	policydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	selftestdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/selftest"
	settingsdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	computerlease "github.com/legrch/farol/apps/engine/modules/computer/infra/lease"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	custodyrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/custody"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/evidence"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/settings"
	"github.com/legrch/farol/apps/engine/modules/task/desktop/delegation"
	taskid "github.com/legrch/farol/apps/engine/modules/task/infra/id"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/progress"
)

// settingsArea wires the Settings mutation route of a profile qualified for
// mutation storage.
type settingsArea struct {
	lifetime  context.Context
	launch    launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]
	peer      wire.Context
	stores    *storageArea
	computers *computerArea
	owned     *owners

	writer *settingssvc.Service
	owners assembly.Lazy[*settingsdesktop.Owner]
}

// selection is whose settled mutations the journal is read for.
func (a *settingsArea) selection() mutationrepo.SettledSelection {
	return mutationrepo.SettledSelection{OwnerID: a.launch.OwnerID, ProfileID: a.launch.Profile.ProfileID, ComputerID: a.launch.ComputerID}
}

// readHistory reads the retained process history a fresh session starts over.
func (a *settingsArea) readHistory(ctx context.Context) (bool, error) {
	return a.owned.mutationStore.FreshHistory(ctx, a.owned.fresh != nil, a.selection())
}

// readBaseline reads whether the journal admits staging.
func (a *settingsArea) readBaseline(ctx context.Context) bool {
	return a.owned.mutationStore.StagingBaseline(ctx, a.selection())
}

// mutations is the mutation owner over the journal and the native writer.
func (a *settingsArea) mutations() (*settingsdesktop.Owner, error) {
	return a.owners.Get(func() (*settingsdesktop.Owner, error) {
		return SettingsMutations(a.owned.ingress.held, a.owned.ingress.root, a.owned.ingress.operations, computercapability.MutationOwners{Repository: a.owned.mutationStore, Native: a.computers.files, Digester: filesystem.Digester{}})
	})
}

// configureSelfTest gives the self-test its baseline, stage owner and lifetime.
func (a *settingsArea) configureSelfTest(baseline bool) {
	_, _ = a.owned.mutations.SelfTest.Configure(context.Background(), selftestsvc.ConfigureCommand{Baseline: baseline, Owner: a.owned.stageOwner, Lifetime: a.lifetime})
}

// startDocument composes the one writer of the settings document in this state
// directory, which migrates it before the first command. A file that cannot be
// read does not fail the start: the writer answers why.
func (r *nativeRuntime) startDocument(ctx context.Context, area *settingsArea, directory string) error {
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
	area.writer = settingssvc.New(settingssvc.Dependencies{Documents: files, Held: files.Held(), Timers: systemclock.System{}, History: r.store, Stops: r.store, Tasks: tasks, Models: models, Leases: leases,
		NewID: func() string { return area.launch.ComputerID }, Delivery: area.launch.SettingsMutations, WithTimeout: context.WithTimeout,
		// An owed publication is made under the reservation, which the owner of
		// the authority takes once it is composed; before that it is refused.
		Hold: func(ctx context.Context) (func(), bool) { return r.reserving.HoldSettled(ctx) }, Now: time.Now,
		BuildID: r.buildID, Work: hostsvc.Desktop{Owner: r.desktopFacts}.Work,
		Publication: func(ctx context.Context) (func(), string) { return r.reserving.HoldPublication(ctx) },
		// A settled read of the settings waits for a change under way too.
		Changing: func() bool { return r.reserving.Held(context.Background()) }})
	// start: the reading, with what an older file needs.
	if _, err := area.writer.Initialize(ctx, settingssvc.InitializeCommand{Fresh: area.launch.StartupMode == "fresh"}); err != nil {
		return err
	}
	// connect: the authority of the approval the writer publishes.
	served := &policydesktop.Authority{Deactivate: r.ingress.publisher().DeactivateAfterAdmission, Publish: r.ingress.publisher().Approved, Replace: r.ingress.publisher().Amend,
		NewID: envelope.NewID, Now: time.Now,
		Cut: func(ctx context.Context) error {
			_, err := r.ingress.root.Withdraw(ctx, publication.WithdrawCommand{})
			return err
		}}
	if _, err := area.writer.Attach(ctx, settingssvc.AttachCommand{Authority: served}); err != nil {
		return err
	}
	r.settings, r.settingsClaim = area.writer, settingsrpc.Claims()
	// wire: the owner of the connector key, over that writer.
	return r.startCustody(area, directory)
}

// measures lets what the desktop measures of its Codex travel beside the saved
// facts where the launch may control tasks. One that may not still asks for it while
// unfinished says that the owner may have to stop a task an earlier one made.
func (r *nativeRuntime) measures(control bool, unfinished func() bool) {
	_ = lifetime.Owned(r.settings, func(s *settingssvc.Service) error {
		_, enabled := s.Enable(context.Background(), settingssvc.EnableCommand{On: control})
		_, owed := s.Owe(context.Background(), settingssvc.OweCommand{Unfinished: unfinished})
		return errors.Join(enabled, owed)
	})()
}

// startCustody composes the one owner of the connector key and the app
// verification. The key's folder is private beside the state directory and the
// claims are in the folder of the connector's launch, as the desktop laid both
// out; no request names either. Nothing is read or written here.
func (r *nativeRuntime) startCustody(area *settingsArea, directory string) error {
	keys, err := custodyrepo.Open(filepath.Join(filepath.Dir(directory), "farol-private", "secure-mcp-connector"))
	if err != nil {
		return err
	}
	claims, err := custodyrepo.OpenClaims(filepath.Join(directory, "secure-mcp-connector", "computer-authority"))
	if err != nil {
		return err
	}
	r.claims = claims
	r.custody = custodysvc.New(custodysvc.Dependencies{
		Authority: &r.reserving, Records: settingssvc.Credentials{Settings: area.writer}, Keys: keys, Claims: claims,
		Process: startsvc.Process{Tunnel: r.tunnelState, Starts: &r.starting,
			Left: func(ctx context.Context) error { return r.client.Left(ctx) }},
		Proofs: connectordesktop.Proofs{Connector: r.connector}, BuildID: r.buildID, Now: time.Now, Slot: r.slot,
		NewID: func() string { id, _ := (taskid.Random{}).New(); return id }})
	return nil
}

// Connect joins the backend's tunnel owner with this runtime before anything is
// served: the key's owner asks what the tunnel holds and the folder commands
// whether its client runs. The tunnel's owner asks the connection's.
func (r *nativeRuntime) Connect(tunnel *tunnelsvc.Service) {
	r.tunnel = tunnel
	_, _ = tunnel.Judged(context.Background(), tunnelsvc.JudgedCommand{By: r.judge})
}

// tunnelState is what the tunnel's owner holds when it is asked, zero where no
// tunnel was joined.
func (r *nativeRuntime) tunnelState() computerclient.TunnelState {
	held, _ := r.tunnel.State(context.Background(), tunnelsvc.StateQuery{})
	return held.State
}

// readShell verifies the launch's trusted Shell support, or on Linux the host's
// own, and selects it; a launch without usable support selects no Shell.
func (a *settingsArea) readShell() computercapability.ShellSelection {
	computer := a.stores.computer
	host := shellinfra.Host(a.launch.Shell, shellinfra.Launch{ChildLaunchID: a.launch.ChildLaunchID, Home: a.launch.Home, SettingsMutations: a.launch.SettingsMutations})
	return shellinfra.Selection(a.lifetime, host, accessrepo.Clock{}, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode), envelope.ValidID)
}

// SettingsMutations composes the Settings mutation owner of a root over a
// qualified exclusive journal/native owner.
func SettingsMutations(held rootinfra.Root, root *publication.Service, operations *operationsvc.Service, writes computercapability.MutationOwners) (*settingsdesktop.Owner, error) {
	if err := connectordesktop.Owned(root != nil); err != nil {
		return nil, err
	}
	return settingsdesktop.NewOwner(settingsdesktop.OwnerDependencies{Root: root, Identity: held.Identity, Renew: renewal(root),
		Authority: settingsdesktop.Approval(settingsAuthority(held, root)),
		Clock:     held.Clock, Fallback: accessrepo.Clock{}, Claim: held.Claim, Claims: operations, Writes: writes})
}

// SettingsSource is the Settings authority over the parts a root holds now.
func SettingsSource(held rootinfra.Root, root *publication.Service) settingsdesktop.Source {
	_, approvals := held.Store().(accessrepo.OwnerApprovals)
	return settingsdesktop.Source{Root: root, Approvals: approvals, Native: held.Native()}
}

func settingsAuthority(held rootinfra.Root, root *publication.Service) func(context.Context, wire.ComputerAuthorityPublication) (*publication.Lease, error) {
	return func(ctx context.Context, requested wire.ComputerAuthorityPublication) (*publication.Lease, error) {
		return SettingsSource(held, root).Authority(ctx, requested)
	}
}

// SettingsReads is the owner Settings listing over the parts a root holds when a
// call reads them.
func SettingsReads(held rootinfra.Root, root *publication.Service) *browsesvc.Settings {
	return browsesvc.NewSettings(browsesvc.SettingsDependencies{Native: held.Native, Renew: renewal(root), Clock: held.Clock,
		Lease: func(ctx context.Context, requested connector.Publication) (computercapability.CurrentOwnerApproval, error) {
			return SettingsSource(held, root).Approval(ctx, requested)
		}})
}

// startSettings is the Settings step of the start: the mutation journal, the
// stage owner, the mutation owner and the Shell selection. External MCP and
// Settings share that journal, native owner, retained attempt map and retirement
// fence; no second executor opens.
func (r *nativeRuntime) startSettings(ctx context.Context, settings *settingsArea) (err error) {
	// Each read of a large journal says that it moves, so that the desktop waits
	// for this start.
	defer progress.Report(ctx)()
	// open: the mutation journal.
	r.mutationStore, err = mutationrepo.New(ctx, settings.stores.mutationRoot())
	if err != nil {
		return err
	}
	// verify: what the journal retains, for a fresh session and for staging.
	r.historicalProcessUnknown, err = settings.readHistory(ctx)
	if err != nil {
		return err
	}
	baseline := settings.readBaseline(ctx)
	// wire: the stage owner and the mutation owner.
	r.stageOwner, err = settings.stores.stage()
	if err != nil {
		return err
	}
	r.mutations, err = settings.mutations()
	if err != nil {
		return err
	}
	// start: the custody of the self-test.
	settings.configureSelfTest(baseline)
	// verify: the profile roots, again.
	if _, _, err := r.profile.Roots(); err != nil {
		return err
	}
	// connect: the connector reads both when it is called, never during start.
	r.ingress.mutations = r.mutations
	r.ingress.processes = settings.readShell()
	return nil
}

// openSettings opens the settings document when this start serves a state
// directory, its mutation route when the launch qualified one, and the folder
// commands over both.
func (r *nativeRuntime) openSettings(ctx context.Context, area *settingsArea) error {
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

// folderConnector reads the tunnel when it is asked, which is after Connect.
type folderConnector struct{ runtime *nativeRuntime }

// Running reports a tunnel client under way, false where no tunnel was joined.
func (c folderConnector) Running() bool {
	client, _ := c.runtime.tunnel.Running(context.Background(), tunnelsvc.RunningQuery{})
	return client.Running
}

// startFolders composes the folder commands of a launch that serves a settings
// document: its writer records them and the published approval serves their
// reads. Where the launch also has a mutation owner, that owner's one delivery
// takes their edit, and retirement freezes it; elsewhere an edit is refused
// before anything is saved.
func (r *nativeRuntime) startFolders(area *settingsArea, directory string) error {
	published := publication.Folders{Root: r.ingress.root}
	edits, err := deliverysvc.NewFolders(r.mutations, settingssvc.Deliveries{Settings: area.writer,
		Scope: settings.Scope{ProfileID: area.launch.Profile.ProfileID, OwnerID: area.launch.OwnerID}}, published)
	if err != nil {
		return err
	}
	r.settingsDelivery = edits.Delivery
	commands := foldersvc.New(foldersvc.Dependencies{
		Records: settingssvc.Folders{Settings: area.writer}, Roots: folderrepo.Roots{},
		Browser: browsesvc.Folders{Publication: published, Native: r.ingress.native, Clock: r.ingress.publicationClock}, Edits: edits,
		// The desktop's own journal of the edits it admitted before this core did.
		Journal:   folderrepo.Journal{Root: filepath.Join(directory, "workspace-mutations")},
		Connector: folderConnector{r}, BuildID: r.buildID, Home: area.launch.Home, Now: time.Now,
		NewID: profile.NewID, WithTimeout: context.WithTimeout, Slot: r.slot,
	})
	r.startConnection(newAuthority(r, directory, area.launch.Home, area.writer, commands))
	return nil
}

// stopRestores ends what the writer publishes by itself, before the publication is
// closed: a Restore that met it closed would lose the writer.
func stopRestores(s *settingssvc.Service) error {
	_, err := s.StopRestores(context.Background(), settingssvc.StopRestoresCommand{})
	return err
}

// retireSettings ends the restoring and the waiting of the desktop for the next
// state, for a runtime that retires or closes.
func retireSettings(s *settingssvc.Service) error {
	if err := stopRestores(s); err != nil {
		return err
	}
	_, err := s.Quiesce(context.Background(), settingssvc.QuiesceCommand{})
	return err
}

// typed are the methods of the typed contracts, as far as this launch has their
// services.
func (r *nativeRuntime) typed() (map[string]envelope.Method, error) {
	claim, state := r.settingsClaim, settingsrpc.New(r.settings).Shown
	return invocation.Open(
		bind.Chat(bind.ChatServices{
			Archive: r.retiredArchive, History: r.history, Operations: r.operations, Saved: r.savedChat, Checks: r.checks,
			Sender: r.conversations.Sender, Tasks: r.prepared, Retirement: r.retirement,
			Turns: r.conversations.Service, Reads: r.reads, Browser: r.browser,
		}),
		bind.Session(r.fresh != nil, r.session),
		bind.Route(r.codexRoute, claim),
		bind.Registry(r.liveTasks),
		bind.HandoffOwner(r.handoff.Owner()),
		bind.Launch(r.launch.lifetime, r.launch.fence, r.launch.kept),
		bind.Check(r.ingress.checkOwner),
		bind.Browse(SettingsReads(r.ingress.held, r.ingress.root)),
		bind.Host(r.desktopFacts),
		bind.Settings(r.settings, claim),
		// A launch without a settings document has no owner of the key either.
		bind.Custody(r.custody, state, claim),
		bind.Folders(r.folders, state, r.folderAdmissions, claim),
		bind.Authority(r.reserving.Authority, state, claim),
		bind.Connection(r.connection, state, r.handedOff(), claim),
		bind.Delivery(r.delivery),
		bind.SelfTest(r.connector != nil, SelfTestSelection(func() selftestdesktop.Join[*connectordesktop.Slot, connectordesktop.SlotPort] {
			return r.ingress.selfTest(r.connector)
		})),
		bind.Update(r.updater),
		bind.Support(evidencerpc.Where(r.settings != nil && r.support != nil, r.support), claim),
	)
}
