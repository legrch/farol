package boot

import (
	"io"

	"github.com/legrch/farol/apps/engine/boot/container"
	inspectioncommand "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	evidencecommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/evidence"
	hostcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/host"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	servercommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/server"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
	fenceinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/fence"
	processinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/command"
)

// commandTable registers every command, serve included, by its exact first
// argument. A one-shot command is named by its module and built by its root in
// apps/engine/boot/container when it runs, so registering builds no graph. An entry with
// another stream signature is a plain forwarding function that passes the same
// values on; no stream is wrapped.
func commandTable() (command.Table, error) {
	inspection := func() inspectioncommand.Dependencies { return container.ChatInspection(BuildID) }
	return command.New(
		deferred(launcher.New, container.ReleaseLauncher),
		deferred(inspectioncommand.NewTerminal, inspection),
		deferred(evidencecommand.New, container.SupportReport),
		command.Command{Name: servercommand.Name, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			service, err := container.ComputerServer()
			if err != nil {
				return 1
			}
			return servercommand.New(service).Run(args, in, out, diagnostics)
		}},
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
		launchcommand.New(launchcommand.Dependencies[tasklaunch.Flag, *tasklaunch.Flag, *tasklaunch.Read, *shellinfra.Config]{DecodeRead: tasklaunch.Decode, DecodeShell: decodeShellLaunch, ShellLimit: shellinfra.LaunchMaximumBytes, Computer: settingsrepo.SavedComputer, Identifier: envelope.ValidID, Refuse: refuse, Serve: serve}),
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

// decodeShellLaunch decodes the inherited Shell metadata against what the host
// already fixed about this child.
func decodeShellLaunch(raw []byte, launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]) (*shellinfra.Config, error) {
	return shellinfra.DecodeLaunch(raw, shellinfra.Launch{BuildID: BuildID, HostLifetimeID: launch.HostLifetimeID,
		ChildLaunchID: launch.ChildLaunchID, Home: launch.Home, SettingsMutations: launch.SettingsMutations}, envelope.ValidID)
}
