package boot

import (
	"io"

	"github.com/legrch/netgex/command"

	"github.com/legrch/farol/apps/engine/boot/container"
	inspectioncli "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	runsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	evidencecli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/evidence"
	hostcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/host"
	computerlaunchcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	servercli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/server"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	tunnelclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
	launchercli "github.com/legrch/farol/apps/engine/modules/release/inbound/cli/launcher"
	tasklaunchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"github.com/legrch/farol/pkg/envelope"
	fenceinfra "github.com/legrch/farol/pkg/fence"
)

// commandTable registers every command, serve included, by its exact first
// argument. A one-shot command is named by its module and built by its root in
// apps/engine/boot/container when it runs, so registering builds no graph. An entry with
// another stream signature is a plain forwarding function that passes the same
// values on; no stream is wrapped.
func commandTable() (command.Table, error) {
	inspected := func() inspectioncli.Deps { return container.ChatInspection(BuildID) }
	return command.New(
		deferred(launchercli.New, container.ReleaseLauncher),
		deferred(inspectioncli.NewTerminal, inspected),
		deferred(evidencecli.New, container.SupportReport),
		command.Command{
			Name: servercli.Name,
			Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
				service, err := container.ComputerServer()
				if err != nil {
					return 1
				}
				return servercli.New(service).Run(args, in, out, diagnostics)
			},
		},
		hostcli.New(func(diagnostics clientport.Diagnostics) runsvc.Host {
			return runsvc.For(container.ComputerHost(BuildID), diagnostics)
		}),
		// The leader of the tunnel client's process group. It owns its own
		// pipes and descriptors.
		command.Command{
			Name: tunnelclient.AnchorCommand,
			Run: func(args []string, _ io.ReadCloser, _ io.WriteCloser, _ io.Writer) int {
				return tunnelclient.Anchor(args)
			},
		},
		// The leader of one confined command's process group. It speaks only on
		// its own channel to the engine.
		command.Command{
			Name: processclient.WatchdogCommand,
			Run: func(args []string, _ io.ReadCloser, _ io.WriteCloser, _ io.Writer) int {
				return processclient.Watchdog(args)
			},
		},
		// The supervisor and the first stage of a fenced Linux command. They
		// read their own pipes and refuse any parent but this same binary.
		command.Command{
			Name: fenceinfra.Command,
			Run: func(args []string, _ io.ReadCloser, _ io.WriteCloser, _ io.Writer) int {
				return fenceinfra.Run(args)
			},
		},
		computerlaunchcli.New(computerlaunchcli.Deps[tasklaunchcli.Flag, *tasklaunchcli.Flag, *tasklaunchcli.Read, *shellclient.Config]{
			DecodeRead:  tasklaunchcli.Decode,
			DecodeShell: decodeShellLaunch,
			ShellLimit:  shellclient.LaunchMaximumBytes,
			Profiles:    func() computerlaunchcli.Profiles { return container.ComputerProfiles() },
			Identifier:  envelope.ValidID,
			Refuse:      refuse,
			Serve:       serve,
			Check:       check,
		}),
	)
}

// deferred is the command of one module constructor whose dependencies are built
// only when it runs: each run asks root for them and builds the command over
// them. The name stays the constructor's own; it is read from a command over
// zero dependencies, which is never run, so a constructor must do no more than
// capture them.
func deferred[D any](build func(D) command.Command, root func() D) command.Command {
	var none D
	return command.Command{
		Name: build(none).Name,
		Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return build(root()).Run(args, in, out, diagnostics)
		},
	}
}

// decodeShellLaunch decodes the inherited Shell metadata against what the host
// already fixed about this child.
func decodeShellLaunch(raw []byte, launch computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config]) (*shellclient.Config, error) {
	return shellclient.DecodeLaunch(raw, shellclient.Launch{
		BuildID:           BuildID,
		HostLifetimeID:    launch.HostLifetimeID,
		ChildLaunchID:     launch.ChildLaunchID,
		Home:              launch.Home,
		SettingsMutations: launch.SettingsMutations,
	}, envelope.ValidID)
}
