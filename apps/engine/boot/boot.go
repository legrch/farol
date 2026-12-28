package boot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"

	"github.com/legrch/farol/apps/engine/boot/container"
	inspectioncommand "github.com/legrch/farol/apps/engine/modules/chat/command/inspection"
	recoverycommand "github.com/legrch/farol/apps/engine/modules/chat/command/recovery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	evidencecommand "github.com/legrch/farol/apps/engine/modules/computer/command/evidence"
	hostcommand "github.com/legrch/farol/apps/engine/modules/computer/command/host"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/command/launch"
	servercommand "github.com/legrch/farol/apps/engine/modules/computer/command/server"
	tunneldesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/tunnel"
	fenceinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/fence"
	processinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	installcommand "github.com/legrch/farol/apps/engine/modules/release/command/install"
	"github.com/legrch/farol/apps/engine/modules/release/command/launcher"
	slotcommand "github.com/legrch/farol/apps/engine/modules/release/command/slot"
	updatercommand "github.com/legrch/farol/apps/engine/modules/release/command/updater"
	slotnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
	"github.com/legrch/farol/apps/engine/modules/task/desktop/delegation"
	"github.com/legrch/farol/pkg/envelope"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/netgex/command"
)

// BuildID is set by the build via -ldflags; it cannot be overridden by a client.
var BuildID = "development"

func Serve(ctx context.Context, profileID string, in io.ReadCloser, out io.WriteCloser) error {
	return serve(ctx, profileID, nil, in, out)
}

// refuse answers a handshake as the server of this build would, with a refusal.
func refuse(in io.Reader, out io.Writer, code string) error {
	return desktopserver.Refuse(in, out, BuildID, code)
}

func serve(ctx context.Context, profileID string, launch *launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], in io.ReadCloser, out io.WriteCloser) (result error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return err
	}
	generation := hex.EncodeToString(bytes[:])
	tasks, err := container.TaskMethods()
	if err != nil {
		return err
	}
	tunnel := container.Tunnel()
	// The anchor ends the tunnel's group when this process ends, however it
	// ends; closing also joins the calls under way.
	defer func() {
		// A failed close joins the result and hides nothing that came before.
		_, err := tunnel.Close(context.Background(), tunnelsvc.CloseCommand{})
		if err != nil {
			result = errors.Join(result, err)
		}
	}()
	// As NewNativeRuntime composes it, joined with the tunnel before it serves.
	compose := func(ctx context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], generation string) (launchcommand.Application[map[string]envelope.Method], error) {
		runtime, err := container.NewNativeRuntime(ctx, launch, generation, BuildID)
		if err != nil {
			return nil, err
		}
		runtime.Connect(tunnel)
		return runtime, nil
	}
	return launchcommand.Host(ctx, launch, generation, compose, func(native map[string]envelope.Method) error {
		methods, err := envelope.Merge(tasks, tunneldesktop.Adapter{Service: tunnel}.Methods(), native)
		if err != nil {
			return errors.New("native_method_conflict")
		}
		server, err := desktopserver.New(desktopserver.Config{BuildID: BuildID, ProfileID: profileID, Generation: generation, Methods: methods, ProfileMutations: launch.Mutations()})
		if err != nil {
			return err
		}
		return server.Serve(ctx, in, out)
	})
}

// commandTable registers every command, serve included, by its exact first
// argument. A one-shot command is named by its module and built by its root in
// apps/engine/boot/container when it runs, so registering builds no graph. An entry with
// another stream signature is a plain forwarding function that passes the same
// values on; no stream is wrapped.
func commandTable() (command.Table, error) {
	slot := func() slotcommand.Dependencies[*slotnative.Publisher] { return container.ReleaseSlot(BuildID) }
	recovery := func() recoverycommand.Dependencies { return container.ChatRecovery(BuildID) }
	preservation := func() recoverycommand.Dependencies { return container.ChatPreservation(BuildID) }
	inspection := func() inspectioncommand.Dependencies { return container.ChatInspection(BuildID) }
	return command.New(
		deferred(launcher.New, container.ReleaseLauncher),
		deferred(updatercommand.NewClosed, container.ReleaseClosedHelper),
		deferred(updatercommand.NewOwned, container.ReleaseOwnedHelper),
		deferred(updatercommand.NewLive, container.ReleaseLiveHelper),
		deferred(updatercommand.NewInstallation, func() updatercommand.InstallationDependencies { return container.ReleaseInstallation(BuildID) }),
		deferred(recoverycommand.NewDiscover, preservation),
		deferred(recoverycommand.NewObserve, preservation),
		deferred(recoverycommand.NewPreserve, preservation),
		deferred(slotcommand.New, slot),
		deferred(slotcommand.NewLocalPublication, func() slotcommand.LocalPublication { return container.ReleaseLocalPublication(BuildID) }),
		deferred(slotcommand.NewInterruptedRetirement, func() slotcommand.InterruptedRetirement { return container.ReleaseInterruptedRetirement(BuildID) }),
		deferred(slotcommand.NewSettlement, func() slotcommand.Settlement { return container.ReleaseSettlement(BuildID) }),
		deferred(slotcommand.NewRetirement, func() slotcommand.Retirement { return container.ReleaseRetirement(BuildID) }),
		deferred(slotcommand.NewCleanup, func() slotcommand.Cleanup { return container.ReleaseCleanup(BuildID) }),
		deferred(slotcommand.NewPlacement, func() slotcommand.Placement { return container.ReleasePlacement(BuildID) }),
		deferred(recoverycommand.NewPrepare, recovery),
		deferred(recoverycommand.NewInspect, recovery),
		deferred(recoverycommand.NewInspectPrepared, recovery),
		deferred(recoverycommand.NewPrepareInstalled, recovery),
		deferred(inspectioncommand.NewState, inspection),
		deferred(inspectioncommand.NewTerminated, inspection),
		deferred(inspectioncommand.NewTerminal, inspection),
		deferred(installcommand.New, container.ReleaseInstall),
		deferred(evidencecommand.New, container.SupportReport),
		deferred(servercommand.New, container.ComputerServer),
		deferred(hostcommand.New, func() *run.Service { return container.ComputerHost(BuildID) }),
		// The leader of the tunnel client's process group. It owns its own
		// pipes and descriptors.
		command.Command{Name: tunnelinfra.AnchorCommand, Run: func(args []string, _ io.ReadCloser, _ io.WriteCloser, _ io.Writer) int {
			return tunnelinfra.Anchor(args)
		}},
		// The leader of one confined command's process group. It speaks only on
		// its own channel to the engine.
		command.Command{Name: processinfra.WatchdogCommand, Run: func(args []string, _ io.ReadCloser, _ io.WriteCloser, _ io.Writer) int {
			return processinfra.Watchdog(args)
		}},
		// The supervisor and the first stage of a fenced Linux command. They
		// read their own pipes and refuse any parent but this same binary.
		command.Command{Name: fenceinfra.Command, Run: func(args []string, _ io.ReadCloser, _ io.WriteCloser, _ io.Writer) int {
			return fenceinfra.Run(args)
		}},
		launchcommand.New(launchcommand.Dependencies[delegation.LaunchFlag, *delegation.LaunchFlag, *delegation.ReadLaunch, *shellinfra.Config]{DecodeRead: delegation.DecodeReadLaunch, DecodeShell: decodeShellLaunch, ShellLimit: shellinfra.LaunchMaximumBytes, Computer: settingsrepo.SavedComputer, Identifier: envelope.ValidID, Refuse: refuse, Serve: serve}),
	)
}

// deferred is the command of one module constructor whose dependencies are built
// only when it runs: each run asks root for them and builds the command over
// them. The name stays the constructor's own; it is read from a command over
// zero dependencies, which is never run, so a constructor must do no more than
// capture them.
func deferred[D any](build func(D) command.Command, root func() D) command.Command {
	var none D
	return command.Command{Name: build(none).Name, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return build(root()).Run(args, in, out, diagnostics)
	}}
}

// Run dispatches the exact first argument to its command; diagnostics never use
// stdout. Anything else, and a table that cannot be built, answers with the
// usage line and writes nothing to stdout.
func Run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	commands, err := commandTable()
	if err != nil {
		commands = command.Table{}
	}
	return launchcommand.Dispatch(commands, args, in, out, diagnostics)
}

// decodeShellLaunch decodes the inherited Shell metadata against what the host
// already fixed about this child.
func decodeShellLaunch(raw []byte, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]) (*shellinfra.Config, error) {
	return shellinfra.DecodeLaunch(raw, shellinfra.Launch{BuildID: BuildID, HostLifetimeID: launch.HostLifetimeID,
		ChildLaunchID: launch.ChildLaunchID, Home: launch.Home, SettingsMutations: launch.SettingsMutations}, envelope.ValidID)
}

// NewNativeRuntime composes the native application of one checked launch under
// this build. A failed composition offers no application at all.
func NewNativeRuntime(ctx context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], generation string) (launchcommand.Application[map[string]envelope.Method], error) {
	runtime, err := container.NewNativeRuntime(ctx, launch, generation, BuildID)
	if err != nil {
		return nil, err
	}
	return runtime, nil
}
