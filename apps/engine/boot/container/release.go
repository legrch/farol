// Package container composes what boot runs (ADR-0005). A one-shot command is a
// role of an area: every call assembles a fresh area and asks it for what that
// role uses, so a role builds nothing another one needs, and building opens
// nothing and starts nothing. serve is the one role that opens and starts: the
// start in serve.go runs its steps over the areas, whose getters only wire.
package container

import (
	"context"
	"errors"
	"os"
	"time"

	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	computercap "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	fencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	deliverysvc "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/download"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	imagesvc "github.com/legrch/farol/apps/engine/modules/release/app/services/image"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	installapp "github.com/legrch/farol/apps/engine/modules/release/app/services/install"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/recovery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/search"
	sweepsvc "github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	updatesvc "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	updaterapp "github.com/legrch/farol/apps/engine/modules/release/app/services/updater"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/verify"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/wait"
	worksvc "github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	installcommand "github.com/legrch/farol/apps/engine/modules/release/command/install"
	"github.com/legrch/farol/apps/engine/modules/release/command/launcher"
	slotcommand "github.com/legrch/farol/apps/engine/modules/release/command/slot"
	updatercommand "github.com/legrch/farol/apps/engine/modules/release/command/updater"
	imagect "github.com/legrch/farol/apps/engine/modules/release/contracts/image"
	updatedesktop "github.com/legrch/farol/apps/engine/modules/release/desktop/update"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	hostclient "github.com/legrch/farol/apps/engine/modules/release/infra/clients/host"
	desktoplauncher "github.com/legrch/farol/apps/engine/modules/release/infra/native/desktop"
	handoffnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	installnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/install"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	slotnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
	stagenative "github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
	sweepnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/sweep"
	treenative "github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
	updaternative "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	verificationnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
	deliveryrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/delivery"
	deliveryrpc "github.com/legrch/farol/apps/engine/modules/release/rpc/delivery"
	registryrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	"github.com/legrch/farol/pkg/assembly"
	"github.com/legrch/farol/pkg/envelope"
)

// releaseArea is what Release's commands and serve's update methods are built
// from.
type releaseArea struct {
	updaterService assembly.Once[*updaterapp.Service]
	installedOnce  assembly.Once[*updatesvc.Lifetime]
	bringing       assembly.Once[*deliverysvc.Service]
	// helpers is the launcher's side of a helper's life; only serve has one.
	helpers *desktoplauncher.Channel
}

// updateOwners is what serve keeps of updates from its first step on. helpers is
// how the desktop launcher keeps an installer helper alive. updates and delivery,
// the typed server of its work, are there together or not at all.
type updateOwners struct {
	updates  *installedUpdates
	delivery *deliveryrpc.Server
	helpers  *desktoplauncher.Channel
}

// inheritedOwners takes the launcher's pipes over before serve starts any child:
// one that inherited them would keep them open.
func inheritedOwners(lifetime [2]int) updateOwners {
	return updateOwners{helpers: desktoplauncher.Inherited(lifetime)}
}

// ReleaseLauncher is the role of the desktop launcher command.
func ReleaseLauncher() launcher.Dependencies { return new(releaseArea).launcher() }

// ReleaseClosedHelper is the role of the closed updater helper.
func ReleaseClosedHelper() updatercommand.Dependencies { return new(releaseArea).closedHelper() }

// releaseInitiator wires the replacement from outside the application without
// opening serve, creating a store or taking a lock at composition time.
func releaseInitiator() *updaternative.Initiator {
	return updaternative.NewInitiator(func(ctx context.Context, computer string) (updaternative.ProfileClaim, error) {
		return accessrepo.ClaimExisting(ctx, computer)
	}, recoverynative.RefusePending, ReleaseWorkReadersFor, ReleaseDrain, wait.Waits{})
}

// ReleaseDrain excludes MCP sessions and Computer mutations under the
// caller's existing profile claim. It never starts a replacement session.
func ReleaseDrain(ctx context.Context, state string, current func() error) (updaternative.ComputerDrain, error) {
	root := computerAuthority(state)
	members, err := lifecyclerepo.New(root)
	if err != nil {
		return nil, err
	}
	claim, err := members.ClaimClosed(ctx)
	if err != nil {
		return nil, err
	}
	var fence *fencerepo.Drain
	held, err := lifecyclesvc.HoldClosed(ctx, members, claim, func(check func() error) (computercap.ExecutionDrain, error) {
		files, err := fencerepo.ForClosedDrain(root, current, check)
		if err != nil {
			return nil, err
		}
		fence = files
		return fencesvc.DrainClosed(ctx, files, mutationrepo.Retired{Root: root}, time.Now)
	})
	if err != nil {
		return nil, err
	}
	return &releaseExclusion{Closed: held, lifetime: claim, fence: fence}, nil
}

// Closed owns the claim and releases it after the execution drain. Boot
// lends the same lock to the one child without passing a file into app.
type releaseExclusion struct {
	*lifecyclesvc.Closed
	lifetime *lifecyclerepo.Claim
	fence    *fencerepo.Drain
}

func (h *releaseExclusion) MutationDirectory(ctx context.Context) (*os.File, error) {
	return h.fence.MutationDirectory(ctx, h.Check)
}

func (h *releaseExclusion) Duplicate() (*os.File, error) { return h.lifetime.Duplicate() }

// ReleaseWorkReaders composes only the pure decoders of the saved records.
func ReleaseWorkReaders() handoffnative.WorkReaders {
	return handoffnative.WorkReaders{
		Settings: settingssvc.InspectOffline,
		Tasks:    registryrepo.InspectOffline,
		Journal:  operationrepo.InspectOffline,
	}
}

// ReleaseWorkReadersFor binds every present settings observation to the
// Computer named by the retained desktop marker, both before and after drain.
func ReleaseWorkReadersFor(computerID string) handoffnative.WorkReaders {
	readers := ReleaseWorkReaders()
	readers.Settings = func(raw []byte) (*int64, error) {
		return settingssvc.InspectOfflineFor(raw, computerID)
	}
	return readers
}

// ReleaseOwnedHelper accepts only a transferred installation slot.
func ReleaseOwnedHelper() updatercommand.OwnedDependencies {
	service := composeUpdater(updaternative.OwnedCustody{})
	return updatercommand.OwnedDependencies{Closed: service.Closed, Now: time.Now}
}

// ReleaseLiveHelper is the role of the live updater helper.
func ReleaseLiveHelper() updatercommand.Dependencies { return new(releaseArea).liveHelper() }

// ReleaseLocalPublication builds the local record publication owner.
func ReleaseLocalPublication(buildID string) slotcommand.LocalPublication {
	return slotcommand.LocalPublication{BuildID: buildID, Publish: deliveryrepo.New().PublishLocal}
}

// ReleaseInterruptedRetirement builds the interrupted download owner.
func ReleaseInterruptedRetirement(buildID string) slotcommand.InterruptedRetirement {
	return slotcommand.InterruptedRetirement{BuildID: buildID, Retire: deliveryrepo.New().RetireInterrupted}
}

// ReleaseSettlement builds the local download settlement owner.
func ReleaseSettlement(buildID string) slotcommand.Settlement {
	return slotcommand.Settlement{BuildID: buildID, Settle: deliveryrepo.New().SettleLocal}
}

// ReleaseRetirement builds the local download owner without opening a server.
func ReleaseRetirement(buildID string) slotcommand.Retirement {
	return slotcommand.Retirement{BuildID: buildID, Retire: deliveryrepo.New().RetireLocal}
}

// ReleaseCleanup builds the extraction owner without opening a server.
func ReleaseCleanup(buildID string) slotcommand.Cleanup {
	return slotcommand.Cleanup{BuildID: buildID, Clean: deliveryrepo.New().CleanLocal}
}

// ReleasePlacement builds only the standalone staging operation.
func ReleasePlacement(buildID string) slotcommand.Placement {
	return slotcommand.Placement{BuildID: buildID, Place: deliveryrepo.New().PlaceLocal}
}

// ReleaseSlot is the role of the slot publication command; buildID is the
// compiled identity the host must repeat.
func ReleaseSlot(buildID string) slotcommand.Dependencies[*slotnative.Publisher] {
	return new(releaseArea).slot(buildID)
}

// ReleaseInstall is the role of the install swap command.
func ReleaseInstall() installcommand.Dependencies { return new(releaseArea).install() }

func (a *releaseArea) launcher() launcher.Dependencies {
	return launcher.Dependencies{Executable: os.Executable, Launch: desktoplauncher.Run}
}

func (a *releaseArea) updater() *updaterapp.Service {
	return a.updaterService.Get(func() *updaterapp.Service {
		return composeUpdater(updaternative.Custody{Waits: wait.Waits{}})
	})
}

func composeUpdater(custody client.UpdaterCustody) *updaterapp.Service {
	return updaterapp.New(updaterapp.Dependencies{Custody: custody, Installation: updaternative.Installation{}, Clock: updaternative.Clock{}, Gates: updaternative.Gates{}, Protocols: protocol.Binder{Parser: input.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}, Milestones: execution.Milestones{}, Recovery: recovery.Policies{}, Waits: wait.Waits{}})
}

// images is Release's answer to whether an application image is the one a digest
// names. It reads a tree when it is asked and holds nothing.
func (a *releaseArea) images() *imagect.Contract {
	return imagect.New(imagesvc.New(treenative.Measurer{}))
}

// updates is the installed updater on serve. It is built when the desktop opens it,
// so this opens and starts nothing.
func (a *releaseArea) updates() *updatesvc.Lifetime {
	return a.installedOnce.Get(func() *updatesvc.Lifetime {
		return updatesvc.NewLifetime(updatesvc.Dependencies{Clock: updaternative.Clock{}, Timers: updaternative.Clock{}, Gate: updaternative.Gates{}.Gate(), Keeper: a.helpers, NewID: envelope.NewID})
	})
}

// delivery is the owner of an update from its release to the offer to restart.
// Its extractions are cleaned only when the desktop asks, by this one core: serve
// holds the claim of the profile.
func (a *releaseArea) delivery() *deliverysvc.Service {
	return a.bringing.Get(func() *deliverysvc.Service {
		image := verificationnative.NewImage(treenative.Measurer{}, signature.Pinned())
		service := composeDelivery(image, hostclient.New())
		service.Live = deliverysvc.Live{
			Process:   func() client.LiveProcess { return updaternative.NewLiveProcess(image) },
			Protocols: protocol.Binder{Parser: input.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}},
			Encode:    inputnative.EncodeLive, Account: updaternative.Account{}, Lifetime: a.helpers, Clock: updaternative.Clock{},
		}
		return service
	})
}

// ReleaseOffline wires only the borrowed owners and the independently
// selected private tools. There is no browser, network client or sweep.
func ReleaseOffline(target *verificationnative.Target, backup *updaternative.Backup) deliverysvc.Offline {
	owners := backup.Owners()
	return deliverysvc.Offline{
		Service: composeDelivery(target, hostclient.Offline{}),
		Owner:   owners, Work: owners.SavedWork, Backup: backup,
	}
}

// ReleaseInstallation builds the replacement from outside the application. The
// account, the files and every claim are deferred until the command has read its
// request.
func ReleaseInstallation(buildID string) updatercommand.InstallationDependencies {
	return updatercommand.InstallationDependencies{
		ID: deliveryrepo.New().ID,
		Open: func(path, digest string) (updaterdomain.Installation, error) {
			raw, err := inputnative.ReadInstallation(path, digest)
			if err != nil {
				return updaterdomain.Installation{}, err
			}
			return inputnative.DecodeInstallation(raw, buildID)
		},
		Run: func(ctx context.Context, request updaterdomain.Installation, cmd deliverysvc.ApplyCommand) (*deliverysvc.ApplyResult, error) {
			return releaseInstallation(request, cmd.RecoveryID).Run(ctx, cmd)
		},
	}
}

func releaseInstallation(request updaterdomain.Installation, recoveryID string) deliverysvc.Installation {
	return deliverysvc.Installation{Now: time.Now, WithOwner: func(ctx context.Context, session *updaterdomain.ClosedCommand, prepare func(context.Context, client.ClosedSite) (time.Time, error), run func(context.Context, deliverysvc.LocalUpdate) error) error {
		home, err := updaternative.Account{}.Home(ctx)
		if err != nil {
			return err
		}
		return releaseInitiator().WithPackage(ctx, session, updaternative.LocalPackage{Home: home, RecoveryID: recoveryID, Installation: request}, stagenative.New().CheckLocal, prepare,
			func(active context.Context, target *verificationnative.Target, backup *updaternative.Backup) error {
				return run(active, ReleaseLocalUpdate(target, backup))
			})
	}}
}

// ReleaseLocalUpdate composes the offline local owner and its owned handoff.
func ReleaseLocalUpdate(target *verificationnative.Target, backup *updaternative.Backup) deliverysvc.LocalUpdate {
	process := updaternative.NewOwnedProcess(target)
	parser := input.NewRequests(inputnative.JSONDecoder{})
	return deliverysvc.LocalUpdate{
		Offline: ReleaseOffline(target, backup),
		Encode:  inputnative.EncodeClosed,
		Parser:  parser,
		Transfer: updaterapp.Transfer{
			Protocols: protocol.Binder{Parser: parser, Codec: protocolnative.JSONCodec{}},
			Exchange:  backup.Owners().Sender(process), Process: process,
		},
	}
}

func composeDelivery(image interface {
	client.DeliveryImage
	Tools(context.Context) (verificationnative.Tools, error)
}, source interface {
	client.ReleaseReader
	client.ArchiveSource
}) *deliverysvc.Service {
	archives, disk := stagenative.New(), deliveryrepo.New()
	packages := verificationnative.New(archives, image.Tools)
	return deliverysvc.New(deliverysvc.Dependencies{
		Search:   search.Searches{Service: search.New(source, signature.Pinned())},
		Archives: download.Archives{Service: download.New(source, archives)},
		Local:    download.NewLocal(archives), Fresh: disk,
		Packages: verify.Packages{Service: verify.New(packages)},
		Records:  disk, Updates: disk, Folders: disk, Processes: packages, Image: image, Slot: slotnative.Installed{}, Clock: updaternative.Clock{}, ID: disk.ID, Pin: signature.Pinned(),
	})
}

// installedUpdates is what serve keeps of updates: the updater, and what runs the
// work of the owner of what it brings in and of the one that removes the images of
// earlier versions.
type installedUpdates struct {
	updater *updatesvc.Lifetime
	work    *worksvc.Service
}

func (a *releaseArea) installed() updateOwners {
	works := worksvc.New(worksvc.Dependencies{Gate: updaternative.Gates{}.Gate(), Timers: updaternative.Clock{}, NewID: envelope.NewID})
	return updateOwners{helpers: a.helpers, updates: &installedUpdates{updater: a.updates(), work: works},
		delivery: deliveryrpc.New(works, a.delivery(), sweepsvc.New(sweepnative.New()))}
}

func (u *installedUpdates) methods() map[string]envelope.Method {
	return updatedesktop.New(u.updater).Methods()
}

// shutdown ends the updater first, so that it asks for nothing more, and then
// stops what was being brought in: no child of it outlives the core but an
// installer helper, which goes on.
func (u *installedUpdates) shutdown() error {
	_, ended := u.updater.Shutdown(context.Background(), updatesvc.ShutdownCommand{})
	_, err := u.work.Close(context.Background(), worksvc.CloseCommand{})
	return errors.Join(ended, err)
}

func (a *releaseArea) closedHelper() updatercommand.Dependencies {
	return updatercommand.Dependencies{Closed: a.updater().Closed, Now: time.Now}
}

func (a *releaseArea) liveHelper() updatercommand.Dependencies {
	return updatercommand.Dependencies{Live: a.updater().Live, Now: time.Now}
}

func (a *releaseArea) slot(buildID string) slotcommand.Dependencies[*slotnative.Publisher] {
	return slotcommand.Dependencies[*slotnative.Publisher]{BuildID: buildID, Open: slotnative.New}
}

func (a *releaseArea) install() installcommand.Dependencies {
	files := installnative.Files{}
	return installcommand.Dependencies{WriteAhead: files.WriteAhead, Swap: installapp.New(installapp.Dependencies{Host: installnative.Host{}, Files: files, Profile: installnative.Profile{Pin: signature.Pinned()}, Processes: installnative.Processes{}, Pin: signature.Pinned()}).Swap}
}
